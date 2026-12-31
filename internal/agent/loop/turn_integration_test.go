//go:build integration

package loop_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestTurnWithParallelCalls(t *testing.T) {
	w := newWorld(t, inOrder(
		complete(thinks("blob1"), calls("c1", "save", `{"name":"a"}`), calls("c2", "bash", `{"command":"x"}`),
			calls("c3", "save", `{"name":"b"}`), calls("c4", "bash", `{"command":"y"}`), calls("c5", "none", `{}`)),
		complete(thinks("blob2"), says("m1", "  the answer\n")),
	))
	var together atomic.Int32
	both := make(chan struct{})
	w.bash = func(ctx context.Context, command string) (string, []contracts.ImageRef, error) {
		if together.Add(1) == 2 {
			close(both)
		}
		select {
		case <-both:
			return "ran " + command, nil, nil
		case <-ctx.Done():
			return "", nil, ctx.Err()
		}
	}
	input := w.input("question")
	got, err := w.run(testkit.Context(t), input)
	must(t, err)
	same(t, "answer", got, "the answer")
	same(t, "effects", w.effects(), "a b")
	seen := w.wire.requests()
	same(t, "first request", seen[0].kinds(), "system user")
	same(t, "second request", seen[1].kinds(), "system user reasoning call:c1 call:c2 call:c3 call:c4 call:c5 "+
		"result:c1 result:c2 result:c3 result:c4 result:c5")
	same(t, "bash result", seen[1].output("c2"), `[{"text":"ran x","type":"input_text"}]`)
	if !strings.Contains(seen[1].output("c5"), "Unknown Tank tool: none") {
		t.Errorf("unknown tool: %s", seen[1].output("c5"))
	}
	order := strings.Join(w.started(), " ")
	if strings.Index(order, "save:c1") > strings.Index(order, "save:c3") {
		t.Errorf("order of the Tank tools: %s", order)
	}
	journal := w.journal()
	same(t, "rows", len(journal), 8)
	for _, i := range []int{1, 7} {
		if m := journal[i]; m.Kind != "ASSISTANT" || *m.TokensIn != 100 || *m.TokensOut != 10 {
			t.Errorf("row %d: %+v", i, m)
		}
	}
	again, err := w.run(testkit.Context(t), input)
	must(t, err)
	same(t, "repeated finish", again, "the answer")
	same(t, "requests", len(w.wire.requests()), 2)
}

func TestTankToolsRunOneAfterAnother(t *testing.T) {
	w := newWorld(t, inOrder(
		complete(calls("c1", "save", `{"name":"a"}`), calls("c2", "save", `{"name":"b"}`), calls("c3", "save", `{"name":"c"}`)),
		complete(says("m1", "done")),
	))
	var inside, most atomic.Int32
	w.inTx = func(context.Context) {
		most.Store(max(most.Load(), inside.Add(1)))
		inside.Add(-1)
	}
	_, err := w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	same(t, "order", w.started(), "[save:c1 save:c2 save:c3]")
	same(t, "at once", most.Load(), 1)
	same(t, "rows", w.shape(), "INPUT ASSISTANT c1=OK c2=OK c3=OK ASSISTANT")
}

func TestToolFailuresAreResults(t *testing.T) {
	w := newWorld(t, inOrder(
		complete(calls("c1", "save", `{}`), calls("c2", "bash", `{"command":"panic"}`), calls("c3", "bash", `{"command":"error"}`)),
		complete(says("m1", "done")),
	))
	w.bash = func(_ context.Context, command string) (string, []contracts.ImageRef, error) {
		if command == "panic" {
			panic("text of the panic")
		}
		return "", nil, errors.New("no container")
	}
	_, err := w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	same(t, "panic", w.result("c2").Text, "Error: the tool failed with an internal error.")
	same(t, "error", w.result("c3").Text, "Error: no container")
	for _, m := range w.journal() {
		if m.CallID != nil && (*m.ToolStatus == "OK" || *m.CallID == "c1" && *m.ToolStatus != "REFUSED") {
			t.Errorf("%s has status %s", *m.CallID, *m.ToolStatus)
		}
	}
	if log := w.log.String(); !strings.Contains(log, "turn_integration_test.go:") || strings.Contains(log, "text of the panic") {
		t.Errorf("log: %s", log)
	}
}

func TestCutResponseWithAToolCall(t *testing.T) {
	w := newWorld(t, inOrder(
		cut(calls("c1", "save", `{"name":"a"}`), calls("c2", "save", `{"name":"b`), calls("c3", "bash", `{"comm`)),
		complete(says("m1", "done")),
	))
	got, err := w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	same(t, "answer", got, "done")
	same(t, "effects", w.effects(), "a")
	same(t, "refused", strings.Contains(w.result("c2").Text, "Tool arguments must be an object"), true)
	same(t, "built-in", w.result("c3").Text, "Error: Invalid arguments: a JSON object is required")
}

func TestCutResponseWithTextOnly(t *testing.T) {
	w := newWorld(t, inOrder(cut(says("m1", "half an ans"))))
	got, err := w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	same(t, "answer", got, "half an ans")
}

func TestCutResponseWithNothing(t *testing.T) {
	w := newWorld(t, inOrder(cut(thinks("b")), complete(says("m1", "done"))))
	got, err := w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	same(t, "answer", got, "done")
	same(t, "rows", w.shape(), "INPUT ASSISTANT")

	w = newWorld(t, inOrder(cut(thinks("b")), cut()))
	_, err = w.run(testkit.Context(t), w.input("q"))
	var failure *contracts.TurnFailure
	if !errors.As(err, &failure) || failure.Type != "length" {
		t.Fatalf("got %v", err)
	}
	same(t, "rows", w.shape(), "INPUT")
}

func TestBlankFinalAnswer(t *testing.T) {
	w := newWorld(t, inOrder(
		complete(says("m1", "before the call"), calls("c1", "save", `{"name":"a"}`)), complete(thinks("b"))))
	got, err := w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	same(t, "answer", got, "before the call")

	w = newWorld(t, inOrder(complete(thinks("b")), complete(says("m2", "second"))))
	got, err = w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	same(t, "answer", got, "")
	got, err = w.run(testkit.Context(t), w.input("q2"))
	must(t, err)
	same(t, "answer", got, "second")
	same(t, "an empty message is not sent", w.wire.requests()[1].kinds(), "system user user")
}

func TestFailedAttemptContinuesWithItsHistory(t *testing.T) {
	w := newWorld(t, inOrder(
		complete(calls("c1", "save", `{"name":"a"}`)),
		respond(`"status":"failed","error":{"code":"invalid_prompt","message":"private text"}`, 0, 0),
		complete(says("m1", "done")),
	))
	input := w.input("q")
	_, err := w.run(testkit.Context(t), input)
	var failure *contracts.TurnFailure
	if !errors.As(err, &failure) || failure.Type != "invalid_prompt" {
		t.Fatalf("got %v", err)
	}
	got, err := w.run(testkit.Context(t), input)
	must(t, err)
	same(t, "answer", got, "done")
	same(t, "effects", w.effects(), "a")
	same(t, "last request", w.wire.requests()[2].kinds(), "system user call:c1 result:c1")
	if strings.Contains(w.log.String()+err2text(err), "private text") {
		t.Error("the text of the provider was shown")
	}
}

func err2text(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestCancelWaitsForToolsAndWritesNothing(t *testing.T) {
	w := newWorld(t, inOrder(complete(
		calls("c1", "bash", `{"command":"x"}`), calls("c2", "fetch", `{"name":"a"}`), calls("c3", "save", `{"name":"b"}`))))
	ctx, cancel := context.WithCancel(testkit.Context(t))
	defer cancel()
	var stopped atomic.Bool
	entered := make(chan struct{})
	w.bash = func(ctx context.Context, _ string) (string, []contracts.ImageRef, error) {
		close(entered)
		<-ctx.Done()
		must(t, w.clock.Sleep(context.Background(), 0))
		stopped.Store(true)
		return "", nil, ctx.Err()
	}
	w.prepared = func(ctx context.Context) {
		<-entered
		cancel()
		<-ctx.Done()
	}
	_, err := w.run(ctx, w.input("q"))
	if !errors.Is(err, context.Canceled) || !stopped.Load() {
		t.Fatalf("got %v, tool stopped: %v", err, stopped.Load())
	}
	same(t, "rows", w.shape(), "INPUT ASSISTANT")
	same(t, "effects", w.effects(), "")
}

func TestCancelDuringARequest(t *testing.T) {
	ctx, cancel := context.WithCancel(testkit.Context(t))
	defer cancel()
	w := newWorld(t, func(ctx context.Context, _ request) (string, error) {
		cancel()
		<-ctx.Done()
		return "", ctx.Err()
	})
	_, err := w.run(ctx, w.input("q"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	same(t, "requests", len(w.wire.requests()), 1)
	same(t, "rows", w.shape(), "INPUT")
}

func TestZeroCharactersAndSecrets(t *testing.T) {
	w := newWorld(t, inOrder(
		complete(thinks("blob"), says("m1", "a\x00b "+secret),
			calls("c1", "bash", `{"command":"echo `+secret+`"}`), calls("c2", "save", `{"name":"`+secret+`"}`)),
		complete(says("m2", "done\x00")),
	))
	w.bash = func(_ context.Context, command string) (string, []contracts.ImageRef, error) {
		same(t, "the command that ran", command, "echo "+secret)
		return "out\x00 " + secret, nil, nil
	}
	got, err := w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	same(t, "answer", got, "done\x00")
	same(t, "result", w.result("c1").Text, "out\x00 [REDACTED]")
	same(t, "refused", strings.Contains(w.result("c2").Text, "Tool arguments contain credentials"), true)
	same(t, "effects", w.effects(), "")
	for _, m := range w.journal() {
		if strings.Contains(string(m.Content), secret) {
			t.Errorf("%s holds the secret", m.Kind)
		}
	}
	second := w.wire.requests()[1]
	same(t, "sent back", second.output("c1"), `[{"text":"out\u0000 [REDACTED]","type":"input_text"}]`)
	same(t, "blob", second.Input[2].Encrypted, "blob")
	same(t, "phase", second.Input[3].Phase, "final_answer")
}

func TestImagesOfResults(t *testing.T) {
	w := newWorld(t, inOrder(
		complete(calls("c1", "read", `{"command":"x"}`)), complete(calls("c2", "bash", `{"command":"y"}`)), complete(says("m", "ok"))))
	w.box.files["/mnt/session/images/a.png"] = "\x89PNG\r\n\x1a\n0000"
	w.bash = func(_ context.Context, command string) (string, []contracts.ImageRef, error) {
		if command == "x" {
			return "", []contracts.ImageRef{{Path: "/mnt/session/images/a.png"}, {Path: "/gone.png"}}, nil
		}
		return "y", nil, nil
	}
	_, err := w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	want := `[{"image_url":"data:image/png;base64,iVBORw0KGgowMDAw","type":"input_image"},` +
		`{"text":"[image is no longer available]","type":"input_text"}]`
	same(t, "second request", w.wire.requests()[1].output("c1"), want)
	same(t, "third request", w.wire.requests()[2].output("c1"), want)
}

func TestDocumentsAndUnknownFilesOfResults(t *testing.T) {
	w := newWorld(t, inOrder(complete(calls("c1", "read", `{"command":"x"}`)), complete(says("m", "ok"))))
	w.box.files["/images/a.pdf"], w.box.files["/images/b.png"] = "%PDF-1.7", "not a picture"
	w.bash = func(context.Context, string) (string, []contracts.ImageRef, error) {
		return "", []contracts.ImageRef{{Path: "/images/a.pdf"}, {Path: "/images/b.png"}}, nil
	}
	_, err := w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	same(t, "result", w.wire.requests()[1].output("c1"),
		`[{"file_data":"data:application/pdf;base64,JVBERi0xLjc=","filename":"a.pdf","type":"input_file"},`+
			`{"text":"[the file is not a PNG, JPEG, GIF, WEBP or PDF file]","type":"input_text"}]`)
}

func TestCredentialsOfATankCallAreNotStored(t *testing.T) {
	w := newWorld(t, inOrder(
		complete(calls("c1", "save", `{"name":"a","password":"hunter2"}`),
			calls("c2", "save", `{"name":"https://example.com/?token=hunter2"}`),
			calls("c3", "bash", `{"command":"echo \u0076ery-secret-value-0123456789","password":"kept"}`),
			calls("c4", "save", `{"name":"z", "n":1.10}`)),
		complete(says("m2", "done")),
	))
	w.bash = func(_ context.Context, command string) (string, []contracts.ImageRef, error) {
		same(t, "the command that ran", command, "echo "+secret)
		return "", nil, nil
	}
	_, err := w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	same(t, "effects", w.effects(), "z")
	for _, id := range []string{"c1", "c2"} {
		same(t, id, strings.Contains(w.result(id).Text, "Tool arguments contain credentials"), true)
	}
	for _, m := range w.journal() {
		if content := string(m.Content); strings.Contains(content, "hunter2") || strings.Contains(content, "ery-secret") {
			t.Errorf("%s holds a credential", m.Kind)
		}
	}
	sent := map[string]string{}
	for _, i := range w.wire.requests()[1].Input {
		if i.Type == "function_call" {
			sent[i.CallID] = i.Arguments
		}
	}
	same(t, "field", sent["c1"], `{"name": "a", "password": "[REDACTED]"}`)
	same(t, "address", sent["c2"], `{"name": "https://example.com/?token=%5BREDACTED%5D"}`)
	same(t, "built-in", sent["c3"], `{"command": "echo [REDACTED]", "password": "kept"}`)
	same(t, "untouched", sent["c4"], `{"name":"z", "n":1.10}`)
}

func TestTheEffortOfTheTurnGoesWithEveryRequest(t *testing.T) {
	w := newWorld(t, inOrder(
		complete(calls("c1", "save", `{"name":"a"}`)), complete(says("m1", "done")), complete(says("m2", "ordinary")),
	))
	deep := w.turn(w.input("research"))
	deep.Effort = "high"
	_, err := w.runner().Run(testkit.Context(t), deep)
	must(t, err)
	_, err = w.run(testkit.Context(t), w.input("question"))
	must(t, err)
	var efforts []string
	for _, request := range w.wire.requests() {
		efforts = append(efforts, request.Reasoning.Effort)
	}
	same(t, "efforts", strings.Join(efforts, " "), "high high medium")
}

func TestADecisionEndsATurnAboutNews(t *testing.T) {
	w := newWorld(t, inOrder(
		complete(calls("c1", "decide", `{}`)),
		complete(calls("c2", "decide", `{"name":"a"}`), calls("c3", "save", `{"name":"b"}`), calls("c4", "bash", `{"command":"x"}`)),
	))
	input := w.input("news")
	got, err := w.runNews(testkit.Context(t), input)
	must(t, err)
	same(t, "answer", got, "")
	same(t, "effects", w.effects(), "a b")
	for part, times := range map[string]int{"INPUT": 1, "ASSISTANT": 2, "c1=REFUSED": 1, "c2=OK": 1, "c3=OK": 1, "c4=OK": 1} {
		same(t, part, strings.Count(w.shape(), part), times)
	}
	same(t, "ends the turn", w.result("c2").EndsTurn, true)
	same(t, "other call", w.result("c3").EndsTurn, false)
	_, err = w.runNews(testkit.Context(t), input)
	must(t, err)
	same(t, "requests", len(w.wire.requests()), 2)
}

func TestADecisionOfAnEarlierTurnEndsNoLaterOne(t *testing.T) {
	w := newWorld(t, inOrder(complete(calls("c1", "decide", `{"name":"a"}`)), complete(says("m1", "done"))))
	_, err := w.runNews(testkit.Context(t), w.input("news"))
	must(t, err)
	got, err := w.runNews(testkit.Context(t), w.input("more news"))
	must(t, err)
	same(t, "answer", got, "done")
}

func TestADecisionInAnAnswerToTheReaderDoesNotEndIt(t *testing.T) {
	w := newWorld(t, inOrder(complete(calls("c1", "decide", `{"name":"a"}`)), complete(says("m1", "corrected"))))
	got, err := w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	same(t, "answer", got, "corrected")
	same(t, "effects", w.effects(), "a")
}
