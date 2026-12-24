package pipeline

import (
	"context"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const spendTimeout = 5 * time.Second

type answer struct {
	score float64
	usage contracts.Usage
}

func (p *Pipeline) known(itemID, key string) (answer, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	given, ok := p.answers[itemID][key]
	return given, ok
}

func (p *Pipeline) remember(itemID, key string, given answer) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.answers[itemID] == nil {
		p.answers[itemID] = map[string]answer{}
	}
	p.answers[itemID][key] = given
}

func (p *Pipeline) forget(itemID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.answers, itemID)
}

func (p *Pipeline) spend(ctx context.Context, itemID string, usages ...contracts.Usage) error {
	if len(usages) == 0 {
		return nil
	}
	spent := newsdb.Score{Now: p.Clock.Now()}
	for _, usage := range usages {
		spent.Calls++
		spent.TokensIn += usage.TokensIn
		spent.TokensOut += usage.TokensOut
	}
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), spendTimeout)
	var watching sync.WaitGroup
	defer watching.Wait()
	defer stop()
	watching.Go(func() {
		select {
		case <-p.Lost:
			stop()
		case <-ctx.Done():
		}
	})
	return newsdb.AddScore(ctx, p.Store, itemID, spent)
}
