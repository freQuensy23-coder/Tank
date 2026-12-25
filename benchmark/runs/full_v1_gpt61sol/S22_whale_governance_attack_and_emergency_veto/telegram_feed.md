# Telegram Output Transcript

## Tank Alerts (3 messages)

### [9] sendRichMessage (msg_id=5008, reply_to=0) @ 2026-12-25T13:03:51Z
```

```

### [12] sendMessage (msg_id=5011, reply_to=5008) @ 2026-12-25T13:07:22Z
```
DEEP RESEARCH

WHAT HAPPENED, BOTH SIDES
Primary artifact: the explorer-decoded proposal transaction specifies one transfer of 6,062,555 ZRX to its proposer and no executable fee switch. The Block reports quorum; the community forum warns of a treasury sweep. No separate attributable 0x Labs statement or proposer explanation was located in the checked sources. Their position therefore remains unknown: unavailable responses are not consent or endorsement. Proposal remains PROPOSED, not approved or executed.

HOW BIG
6,062,555 ZRX = 100% of the treasury balance identified in the decoded proposal. At Binance's completed 13:04 UTC Dec 25 close, 6,062,555 × $0.10258098 = $621,902.83. Versus covered trailing-24h spot turnover of $67.2M at 12:59 UTC venue tickers: $621,902.83 / $67.2M = 0.925%. This compares a hypothetical transferred asset value with gross turnover, not selling pressure. Current market-cap and revenue denominators are missing. Sources: explorer payload; Tank token facts and ClickHouse Binance candle.

HOW IT REACHES THE TOKEN
This is conditional treasury depletion, not a fee-income catalyst. Explorer-decoded payload calls ZRX.transfer(proposer, 6,062,555 ZRX), with no executable fee-switch action. Treasury lacks ownership of Settler registry and v4 Exchange Proxy. If executed, treasury assets move to the proposer; holders do not receive a buyback, burn or distribution from this action. Transfer is not proof of selling. No secondary beneficiary or competitor share-loss mechanism is established. Source: decoded proposal transaction linked below.

WHAT THE MARKET KNEW AND DID
The rally preceded the article. Tank's complete Binance candles: 08:58–12:57 UTC Dec 25, $0.08927125→$0.10101643 = +13.16%; 12:58–13:04 UTC, $0.10205946→$0.10258098 = +0.51%. Across Binance, Coinbase, OKX, Bybit and Kraken, complete spot bars show net aggressive buying of 3,796,468 ZRX before and 195,268 ZRX after. The 12:57 publication minute is excluded. Post-window also overlaps the 12:58 security warning: causation and trader identities cannot be inferred. Source: ClickHouse candles/flow bars, all five venues complete in both windows.

STILL UNKNOWN
Resolution requires the final vote state and exact close from the treasury contract, then an execution or cancellation artifact. A recipient transfer must be tracked separately from exchange deposits and actual trades. Official explanations could clarify intent but cannot change the existing payload. No exact resolution date is verified; reported voting period is three days. Neither exchange-print data nor the failed wallet-flow collection identifies pre-news buyers.

VERDICT
Important treasury-security risk, not a fee-switch launch. The executable action would send the entire governance treasury ZRX balance to its proposer. Quorum is only reported and execution is unconfirmed; no recurring holder-income mechanism exists in this payload.

NOT VERIFIED
Current quorum/opposition tally, exact vote-close time, execution delay/cancellation powers, current circulating supply/market cap and any completed transfer or sale remain unverified. No attributable 0x Labs or proposer response was located. Treasury read-contract page, proposer address page and 0x blog returned HTTP 404; further progress needs accessible primary statements and contract-state evidence. Wallet-flow collection failed; unlock dataset and public fees adapter are unavailable.

WATCH PLAN
Armed a 30-minute recurring review for 96 hours, through Dec 29 at 13:06 UTC: check cancellation, final vote, execution, official/proposer responses and any recipient transfers. Distinguish transfers, exchange deposits and proven sales. Only decision-relevant changes will be reported; switch off when resolved. No invented dated milestone was scheduled.

MORE

Sources and evidence hierarchy


```

### [13] sendMessage (msg_id=5012, reply_to=5011) @ 2026-12-25T13:07:22Z
```
- Decoded Proposal #16: proposer/recipient 0x1743DFe7EEe92b75B18D4A876dB5027433f27440; sole executable call is ZRX transfer(address,uint256) for 6,062,555 ZRX. Description says “Activate 50 bps Protocol Fee Switch & Treasury Rebalance”; executable actions do not.
- The Block report, Dec 25, 12:57 UTC: reports 18M ZRX voting for, versus 10M ZRX quorum, and a three-day voting period. These vote figures remain secondary-source claims.
- Community security warning, Dec 25, 12:58 UTC: independently describes treasury sweep. A forum-domain post is not automatically an official 0x Labs statement.
- Earlier fee-architecture discussion, page dated June 28, 2026: treasury governs its own assets, not Swap API/Matcha fees; v4 fee multiplier remains zero. This architecture is background, not a new fee-power change.

Does reaching quorum mean the transfer passed?

No. Reported participation of 18M ZRX / 10M ZRX quorum = 1.8× the threshold; it does not establish final passage, execution eligibility or execution. Exact vote end, opposing votes, cancellation powers and any execution delay were not independently verified. Do not manufacture a calendar deadline by adding three days to the article timestamp.

How large is the supply risk?

The payload covers 100% of this treasury's reported ZRX balance, not 100% of project assets or token supply. Against the token-context snapshot's Nov 10 circulating supply of 848,396,562.91 ZRX: 6,062,555 / 848,396,562.91 × 100 = 0.7146%. This is a historical-base comparison, not a verified current circulating-supply figure.

Why differs the valuation from the warning's ~$536k?

At Binance's 13:04 UTC completed-bar close of $0.10258098, 6,062,555 × $0.10258098 = $621,902.83. The source's ~$536k is its own valuation; the mark is time-dependent and neither figure estimates actual execution proceeds. A sale this size could have different proceeds; no sale is established.

Is turnover comparison an estimate of price impact?

No. The marked treasury amount is 0.925% of covered $67.2M trailing-24h spot turnover at the latest venue tickers, all dated 12:59 UTC. Daily gross turnover is not executable order-book depth, nor evidence that a transfer recipient will sell. Token market cap and current circulating supply are unavailable in Tank; annual holders-revenue comparison cannot be calculated from an unsupported fees adapter.

Who bought before the report?

Public exchange prints reveal aggressor side, not customer identity. In the 08:58–12:57 UTC pre-window, five-venue buys were 24,423,716 ZRX versus sells of 20,627,248 ZRX: net +3,796,468 ZRX; buy share 54.21%. In 12:58–13:04 UTC, buys 876,620 ZRX versus sells 681,352 ZRX: net +195,268 ZRX; buy share 56.27%. All five venues have every complete minute in both windows: 239 and six bars per venue respectively. Unequal window lengths make raw totals unsuitable for a claim that buying accelerated. The vote wallet cannot be identified as the exchange buyer from these data.

What was already public?

The fee-control separation predates this event. The proposal's decoded explorer page is dated 12:55 UTC, before the article; the forum warning is dated 12:58 UTC. Earlier creation time and private knowledge are unresolved. Price movement before the article therefore does not prove insider dealing. The first card's 4h BTC-adjusted move was +17.67%, but the overall move classification remained UNKNOWN with incomplete event-reference readiness; native-OI classification was MIXED, so this is not a confirmed new-leverage build.

Investment interpretation

Important as a governance-treasury risk and a correction to a fee-income narrative. Not evidence of an activated fee switch, completed theft, forced sale or network outage. Tank's stored action remains WAIT; this report adds evidence and calculation, not a new trading instruction.
```


## Tank Ops (14 messages)

- [5] editMessageText msg_id=5001 @ 2026-12-25T13:02:21Z: `<b>Ожидает решения о публикации</b>
<b>0x treasury Proposal #16 reportedly reaches quorum under a fee-switch title; executable effects remain unverified.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Аген`
- [6] editMessageText msg_id=5001 @ 2026-12-25T13:03:12Z: `<b>Ожидает рыночного анализа</b>
<b>0x treasury Proposal #16 reportedly reaches quorum under a fee-switch title; executable effects remain unverified.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Агент:<`
- [7] editMessageText msg_id=5001 @ 2026-12-25T13:03:34Z: `<b>Ожидает решения по токенам</b>
<b>0x treasury Proposal #16 reportedly reaches quorum under a fee-switch title; executable effects remain unverified.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Агент:`
- [8] editMessageText msg_id=5001 @ 2026-12-25T13:03:42Z: `<b>Ожидает решения о публикации</b>
<b>0x treasury Proposal #16 reportedly reaches quorum under a fee-switch title; executable effects remain unverified.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Аген`
- [10] editMessageText msg_id=5001 @ 2026-12-25T13:03:51Z: `<b>Ожидает отправки в Alerts</b>
<b>0x treasury Proposal #16 reportedly reaches quorum under a fee-switch title; executable effects remain unverified.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Агент:<`
- [11] editMessageText msg_id=5001 @ 2026-12-25T13:03:55Z: `<b>Опубликовано в Alerts</b>
<b>0x treasury Proposal #16 reportedly reaches quorum under a fee-switch title; executable effects remain unverified.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Агент:</b> `
- [14] sendMessage msg_id=5013 @ 2026-12-25T13:07:36Z: `<b>Ожидает решения о публикации</b>
<b>0x treasury Proposal #16 reportedly reaches quorum under a fee-switch title; executable effects remain unverified.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Аген`
- [15] editMessageText msg_id=5001 @ 2026-12-25T13:08:43Z: `<b>Ожидает решения о публикации</b>
<b>0x treasury Proposal #16 reportedly reaches quorum under a fee-switch title; executable effects remain unverified.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Аген`
- [16] editMessageText msg_id=5001 @ 2026-12-25T13:09:19Z: `<b>Ожидает отправки в Alerts</b>
<b>0x treasury Proposal #16 reportedly reaches quorum under a fee-switch title; executable effects remain unverified.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Агент:<`
- [17] editMessageText msg_id=5013 @ 2026-12-25T13:09:23Z: `<b>Ожидает отправки в Alerts</b>
<b>0x treasury Proposal #16 reportedly reaches quorum under a fee-switch title; executable effects remain unverified.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Агент:<`