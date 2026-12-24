package decision1

import (
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	PromptVersion = "decision-1-v1"

	relevant  = "relevant"
	sameEvent = "same_event"

	filterText = "Is `item` about crypto: crypto assets, crypto exchanges, crypto regulation or enforcement, blockchain networks, or one of these projects: Bitcoin, Ethereum, Uniswap, PancakeSwap, Aerodrome, Curve, 1inch, 0x, CoW Protocol, Hyperliquid, Lighter, Aave, Morpho, Euler, Ondo, LayerZero, Quant, Avalanche, NEAR, Plasma, Ethena, World (Worldcoin)?"
	routeText  = "Does `item` report the same real-world event as `event`, or a new development of that event?"
)

func FilterQuestion() contracts.Question { return contracts.Question{Name: relevant, Text: filterText} }

func RouteQuestion() contracts.Question { return contracts.Question{Name: sameEvent, Text: routeText} }

func criteria(name string) (record.Object, error) {
	switch name {
	case relevant:
		return record.Object{
			{Key: "true", Value: "About crypto, even if it reports nothing new or important."},
			{Key: "false", Value: "General finance, technology or politics that does not touch crypto."},
		}, nil
	case sameEvent:
		return record.Object{
			{Key: "true", Value: "The same event, or a development of it: a confirmation, denial, stage change, new detail or new party."},
			{Key: "false", Value: "A different event, even one about the same project, company, exchange or token."},
		}, nil
	}
	return nil, fault.Value("Decision-1 has no question %s", name)
}
