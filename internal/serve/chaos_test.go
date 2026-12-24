//go:build docker && chaos

package serve_test

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const lockHolder = `SELECT l.pid FROM pg_locks l JOIN pg_stat_activity a USING (pid) WHERE l.locktype = 'advisory' AND l.granted AND a.datname = 'tank' AND a.pid <> pg_backend_pid() ORDER BY a.backend_start LIMIT 1`

func rounds(usual int) int {
	n, _ := strconv.Atoi(os.Getenv("CHAOS_ROUNDS"))
	return cmp.Or(n, usual)
}

func seed() uint64 {
	n, _ := strconv.ParseUint(os.Getenv("CHAOS_SEED"), 10, 64)
	return cmp.Or(n, 1)
}

func (s *storm) one(i int) {
	host := paper
	if i%9 == 0 {
		host = company
	}
	s.news(host)
	if i%3 == 0 {
		s.ask("What is going on" + strings.Repeat("?", s.pick(4)))
	}
}

func (s *storm) traffic(every time.Duration) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-ctx.Done():
				return
			case <-time.After(every):
				s.one(i)
			}
		}
	}()
	return func() { cancel(); <-done }
}

func (s *storm) finish(when string) {
	s.t.Helper()
	s.rest(when)
	s.within(time.Minute, when+": the sandboxes stop", func() bool { return s.containers(false) == 0 })
	repeated, unexplained, examples := s.duplicates()
	s.t.Logf("%s: %d messages were sent more than once", when, repeated)
	if unexplained != 0 {
		s.t.Errorf("%s: %d messages were sent again without a reason: %q", when, unexplained, examples)
	}
	s.sound()
}

func TestChaosCalm(t *testing.T) {
	s := newStorm(t, seed(), 300)
	s.begin()
	stop := s.traffic(400 * time.Millisecond)
	time.Sleep(time.Duration(rounds(40)) * time.Second)
	stop()
	s.finish("calm")
}

func TestChaosKill(t *testing.T) {
	s := newStorm(t, seed(), 200)
	s.begin()
	if os.Getenv("CHAOS_FAULTS") != "" {
		s.hurtBy(0.1)
	}
	for i := range rounds(50) {
		s.one(2 * i)
		s.one(2*i + 1)
		time.Sleep(s.between(50*time.Millisecond, 15*time.Second))
		s.kill()
		if i%25 == 24 {
			s.check("kill " + strconv.Itoa(i))
			t.Log(s.summary())
		}
	}
	s.finish("kills")
}

func TestChaosDatabases(t *testing.T) {
	s := newStorm(t, seed(), 200)
	s.begin()
	stop := s.traffic(1500 * time.Millisecond)
	short := func() { time.Sleep(s.between(100*time.Millisecond, 4*time.Second)) }
	type trouble struct {
		name string
		do   func()
	}
	troubles := []trouble{
		{"cut postgres", func() { s.pgProxy.cut() }},
		{"cut clickhouse", func() { s.chProxy.cut() }},
		{"refuse postgres", func() { s.pgProxy.refuse(true); short(); s.pgProxy.refuse(false) }},
		{"refuse clickhouse", func() { s.chProxy.refuse(true); short(); s.chProxy.refuse(false) }},
		{"freeze postgres", func() { s.pgProxy.freeze(true); short(); s.pgProxy.freeze(false) }},
		{"freeze clickhouse", func() { s.chProxy.freeze(true); short(); s.chProxy.freeze(false) }},
		{"restart postgres", func() { docker(t, "restart", "-t", "20", s.postgres); s.postgresUp() }},
		{"kill postgres", func() { docker(t, "kill", s.postgres); short(); docker(t, "start", s.postgres); s.postgresUp() }},
		{"restart clickhouse", func() { docker(t, "restart", "-t", "20", s.market); s.marketUp() }},
		{"no free connections", func() {
			s.asAdmin(`ALTER ROLE tank CONNECTION LIMIT 0`)
			s.pgProxy.cut()
			time.Sleep(s.between(3*time.Second, 10*time.Second))
			s.asAdmin(`ALTER ROLE tank CONNECTION LIMIT -1`)
		}},
		{"read-only postgres", func() {
			s.asAdmin(`ALTER ROLE tank SET default_transaction_read_only = on`)
			s.asAdmin(`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = 'tank' AND pid NOT IN (SELECT pid FROM pg_locks WHERE locktype = 'advisory')`)
			time.Sleep(s.between(3*time.Second, 10*time.Second))
			s.asAdmin(`ALTER ROLE tank RESET default_transaction_read_only`)
			s.asAdmin(`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = 'tank' AND pid NOT IN (SELECT pid FROM pg_locks WHERE locktype = 'advisory')`)
		}},
		{"end one connection", func() {
			s.read(`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = 'tank' AND pid <> pg_backend_pid() ORDER BY random() LIMIT 1`)
		}},
	}
	for i := range rounds(30) {
		one := troubles[s.pick(len(troubles))]
		if only := os.Getenv("CHAOS_ONLY"); only != "" {
			one = troubles[slices.IndexFunc(troubles, func(t trouble) bool { return t.name == only })]
		}
		one.do()
		time.Sleep(s.between(time.Second, 9*time.Second))
		if i%10 == 9 {
			s.check(one.name)
			t.Log(s.summary())
		}
	}
	stop()
	s.finish("databases")
	if n := s.read(`SELECT count(*) || ' ' || min(status_reason) FROM agent_sessions WHERE status = 'FAILED' HAVING count(*) > 0`); n != "" {
		t.Errorf("sessions failed because of the databases: %s", n)
	}
}

func TestChaosFaults(t *testing.T) {
	s := newStorm(t, seed(), 120)
	s.begin()
	stop := s.traffic(2 * time.Second)
	for i := range rounds(20) {
		s.hurtBy(float64(s.pick(45)) / 100)
		time.Sleep(15 * time.Second)
		if s.chance(0.3) {
			s.kill()
		}
		s.check("faults " + strconv.Itoa(i))
	}
	stop()
	s.finish("faults")
}

func TestChaosOutage(t *testing.T) {
	s := newStorm(t, seed(), 120)
	s.begin()
	stop := s.traffic(2 * time.Second)
	hosts := []string{"telegram", "updates", "model", "classify", "search", "feed", "article", "capture"}
	if only := os.Getenv("CHAOS_ONLY"); only != "" {
		hosts = []string{only}
	}
	for i := range rounds(len(hosts)) {
		host := hosts[i%len(hosts)]
		time.Sleep(5 * time.Second)
		s.hurtBy(1, host)
		time.Sleep(30 * time.Second)
		s.hurtBy(0, host)
		s.check("without " + host)
		t.Logf("without %s: items %s; sessions %s; telegram %s", host,
			s.read(`SELECT string_agg(k || '=' || n, ' ' ORDER BY k) FROM (SELECT status || ' ' || coalesce(left(outcome, 60), '') AS k, count(*) AS n FROM items GROUP BY 1) x`),
			s.read(`SELECT string_agg(k || '=' || n, ' ' ORDER BY k) FROM (SELECT status || ' ' || coalesce(status_reason, '') AS k, count(*) AS n FROM agent_sessions GROUP BY 1) x`),
			s.read(`SELECT string_agg(k || '=' || n, ' ' ORDER BY k) FROM (SELECT kind || ' ' || status || ' ' || coalesce(left(error, 60), '') AS k, count(*) AS n FROM telegram_messages GROUP BY 1) x`))
	}
	stop()
	s.finish("outages")
}

func TestChaosSandbox(t *testing.T) {
	s := newStorm(t, seed(), 100)
	s.begin()
	stop := s.traffic(time.Second)
	hits := 0
	for range rounds(400) {
		time.Sleep(s.between(50*time.Millisecond, time.Second))
		output, _ := exec.Command("docker", "ps", "-q", "--filter", labels, "--filter", "network="+s.network).Output()
		running := strings.Fields(string(output))
		if len(running) == 0 {
			continue
		}
		how := [][]string{{"kill"}, {"rm", "-f", "-v"}, {"stop", "-t", "0"}}[s.pick(3)]
		if exec.Command("docker", append(how, running[s.pick(len(running))])...).Run() == nil {
			hits++
		}
	}
	stop()
	t.Logf("%d sandboxes were taken away", hits)
	s.finish("sandboxes")
	if n := s.read(`SELECT count(*) FROM agent_sessions WHERE status = 'FAILED'`); n != "0" {
		t.Errorf("%s sessions failed because of their sandboxes", n)
	}
}

func TestChaosDrain(t *testing.T) {
	s := newStorm(t, seed(), 100)
	s.begin()
	stop := s.traffic(time.Second)
	for i := range rounds(40) {
		time.Sleep(s.between(500*time.Millisecond, 8*time.Second))
		from := wall.Now()
		p := s.signal([]syscall.Signal{syscall.SIGTERM, syscall.SIGINT}[i%2])
		select {
		case <-p.done:
		case <-time.After(40 * time.Second):
			t.Fatalf("stop %d: the service still runs after %s", i, wall.Now().Sub(from))
		}
		if p.failed != nil {
			t.Errorf("stop %d: the exit is %v", i, p.failed)
		}
		if took := wall.Now().Sub(from); took > 20*time.Second {
			t.Errorf("stop %d took %s", i, took)
		}
	}
	stop()
	s.finish("drains")
	if n := s.read(`SELECT count(*) FROM agent_sessions WHERE status = 'FAILED'`); n != "0" {
		t.Errorf("%s sessions failed because of drains", n)
	}
}

func TestChaosTwo(t *testing.T) {
	s := newStorm(t, seed(), 100)
	s.begin()
	stop := s.traffic(time.Second)
	for i := range rounds(12) {
		run := s.command("serve")
		output, err := run.CombinedOutput()
		if err == nil || !strings.Contains(string(output), "Another tank process holds the lock tank:serve") {
			t.Errorf("the second process: %v %s", err, output)
		}
		before := s.starts
		if i%2 == 0 {
			s.kill()
		} else {
			s.read(`SELECT pg_terminate_backend((` + lockHolder + `))`)
		}
		s.settle("the service starts again", func() bool { return s.starts > before })
		time.Sleep(s.between(2*time.Second, 6*time.Second))
	}
	stop()
	s.finish("two processes")
}

func TestChaosClock(t *testing.T) {
	s := newStorm(t, seed(), 200)
	s.begin()
	stop := s.traffic(time.Second)
	for i := range rounds(16) {
		time.Sleep(s.between(3*time.Second, 9*time.Second))
		jump := s.between(time.Minute, 6*time.Hour)
		if i%2 == 1 {
			jump = -jump
		}
		s.clock.change(0, jump)
		t.Logf("the clock moves by %s to %s", jump, s.clock.Now())
		s.check("jump " + jump.String())
	}
	stop()
	s.finish("jumps")
}

func TestChaosDisk(t *testing.T) {
	s := newStorm(t, seed(), 100)
	s.smallDisk("24m")
	s.begin()
	stop := s.traffic(time.Second)
	for i := range rounds(6) {
		time.Sleep(6 * time.Second)
		t.Log(s.flood())
		time.Sleep(s.between(5*time.Second, 20*time.Second))
		s.check("full disk " + strconv.Itoa(i))
		s.free()
	}
	stop()
	s.finish("disk")
	if n := s.read(`SELECT count(*) FROM agent_sessions WHERE status = 'FAILED'`); n != "0" {
		t.Errorf("%s sessions failed because the disk was full", n)
	}
}

const (
	dailyDays = 14
	longStep  = 5
	soakStart = 5 * time.Hour
)

var quiet = []rule{
	{"an event that is quiet for nine days and open", `SELECT e.event_id FROM events e WHERE e.lifecycle = 'OPEN' AND e.last_news_at < @now::timestamptz - interval '9 days'
AND NOT EXISTS (SELECT 1 FROM calls c WHERE c.event_id = e.event_id AND coalesce(c.closed_at, 'infinity') > @now::timestamptz - interval '9 days')
AND NOT EXISTS (SELECT 1 FROM cards c WHERE c.event_id = e.event_id AND c.created_at > @now::timestamptz - interval '9 days')
AND NOT EXISTS (SELECT 1 FROM watches w WHERE w.event_id = e.event_id AND (w.status = 'ARMED' OR w.fired_at > @now::timestamptz - interval '9 days'))`},
	{"a call that is open for eight days", `SELECT call_id FROM calls WHERE closed_at IS NULL AND opened_at < @now::timestamptz - interval '8 days'`},
	{"an armed watch after its end", `SELECT watch_id FROM watches WHERE status = 'ARMED' AND expires_at < @now::timestamptz - interval '1 day'`},
	{"a closed session with a message older than 92 days", `SELECT m.id::text FROM agent_messages m JOIN agent_sessions s USING (session_id)
WHERE s.status = 'CLOSED' AND s.closed_at < @now::timestamptz - interval '92 days'`},
	{"an analysis older than 92 days without a card", `SELECT analysis_id FROM token_analyses a WHERE created_at < @now::timestamptz - interval '92 days'
AND NOT EXISTS (SELECT 1 FROM cards c WHERE a.analysis_id = ANY (c.analysis_ids))`},
	{"a capture target that expired 92 days ago", `SELECT event_id || ' ' || token_id FROM capture_targets WHERE expires_at < @now::timestamptz - interval '92 days'`},
}

func TestChaosSoak(t *testing.T) {
	s := newStorm(t, seed(), 400)
	s.clock.change(0, soakStart)
	s.begin()
	start, from, day := s.clock.Now(), wall.Now(), 0
	for step := range rounds(36) {
		for i := range 10 {
			s.one(step*10 + i)
		}
		if !s.within(3*time.Minute, "the news of a step", func() bool { return s.missing() == "" && len(s.broken(atRest)) == 0 }) {
			break
		}
		s.within(time.Minute, "the timer after a step", func() bool { return len(s.broken(quiet)) == 0 })
		for _, line := range s.broken(quiet) {
			t.Errorf("day %d: %s", day, line)
		}
		if step%4 == 3 {
			s.check("day " + strconv.Itoa(day))
			t.Logf("day %d after %s: %s; connections %d; containers %d of %d; %s; events %s; sessions %s; oldest message %s", day, wall.Now().Sub(from).Round(time.Second),
				s.summary(), s.connections(), s.containers(false), s.containers(true), s.tables(),
				s.read(`SELECT string_agg(k || '=' || n, ' ' ORDER BY k) FROM (SELECT lifecycle AS k, count(*) AS n FROM events GROUP BY 1) x`),
				s.read(`SELECT string_agg(k || '=' || n, ' ' ORDER BY k) FROM (SELECT status AS k, count(*) AS n FROM agent_sessions GROUP BY 1) x`),
				s.read(`SELECT min(created_at) FROM agent_messages`))
		}
		if day < dailyDays {
			day++
		} else {
			day += longStep
		}
		s.clock.change(0, start.Add(time.Duration(day)*24*time.Hour).Sub(s.clock.Now()))
	}
	s.finish("soak")
	size, _ := exec.Command("du", "-sm", s.settings["TANK_DATA_DIR"]).Output()
	t.Logf("data folder %s", size)
}
