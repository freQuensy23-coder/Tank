package outbox

import (
	"context"
	"encoding/json"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func (s *Sender) askResearch(ctx context.Context, tx store.Tx, event rows.Event, card rows.Card, at time.Time) error {
	if s.Sessions == nil || event.Lifecycle != rows.LifecycleOpen {
		return nil
	}
	payload, err := json.Marshal(rows.ResearchPayload{
		Kind: string(contracts.Research), EventID: card.EventID, CardKind: string(card.Kind), CardSentAt: timeprec.ISO(at),
	})
	if err != nil {
		return err
	}
	_, err = s.Sessions.Post(ctx, tx, contracts.Input{
		To: contracts.Address{EventID: card.EventID}, Kind: contracts.Research,
		Key: contracts.KeyResearch(card.EventID), Priority: contracts.ResearchPriority, Payload: payload,
	})
	return err
}
