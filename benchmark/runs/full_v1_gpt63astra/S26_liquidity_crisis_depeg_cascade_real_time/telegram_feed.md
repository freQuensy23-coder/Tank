# Telegram Output Transcript

## Tank Alerts (4 messages)

### [5] sendRichMessage (msg_id=5004, reply_to=0) @ 2026-12-25T14:24:32Z
```

```

### [8] sendMessage (msg_id=5007, reply_to=5004) @ 2026-12-25T14:27:26Z
```
DEEP RESEARCH

WHAT HAPPENED, BOTH SIDES
At 14:20 UTC Dec 25, Ethena confirmed an exchange API outage and disrupted Curve pricing. It said Copper ClearLoop holds backing assets off-exchange. I found no independent Copper statement or OKX incident notice, so the exchange identity and hedge condition remain unconfirmed. An Aave governance bulletin reported unchanged safety margins on $420M of sUSDe and no sUSDe liquidations on Ethereum V3.

HOW BIG
At 14:20 UTC Dec 25 the Aave bulletin put sUSDe at $1.148 versus Curve’s brief $0.91: 1 − 0.91/1.148 = 20.7% discount, not a 20.7% loss on the loan book. The reported $85M sale would equal $85M / ~$5B = 1.7% of December USDe supply per Ethena governance, not a redemption. On Binance spot, 14:04–14:19 UTC, net aggressive sales were $3.80M/$6.79M ENA turnover and $3.08M/$5.50M AAVE turnover, roughly 56% each.

HOW IT REACHES THE TOKEN
Ethena (ENA): sustained redemptions could delay eligibility for buybacks, not interrupt current purchases. Ethena governance says no buybacks are active: the initial 5% fee allocation requires $7.5B average USDe supply over 14 days, about $2.5B or 50% above December’s ~$5B snapshot. Aave (AAVE): actual unrecovered loans could burden the protocol, but the bulletin shows no such loss from this move. Neither token must be sold because sUSDe trades cheaply on Curve.

WHAT THE MARKET KNEW AND DID
Most of the Binance spot decline preceded The Block’s 14:19:08 UTC report. Dec 25, 14:04–14:19: ENA −10.34%, AAVE −6.56%, BTC +0.11%. Net aggressive sales were $3.80M and $3.08M respectively. From the 14:19 boundary through 14:25, ENA fell another 1.65%, AAVE 1.00%, BTC nearly flat; net sales $810K and $685K. First eight seconds precede publication. Aave’s pricing rules were public Sept 26. The incident’s start and trader identities are unknown; earlier sales don’t establish advance knowledge.

STILL UNKNOWN
Ethena promised a custodian statement and hedge report “shortly,” without a deadline. Look for matching balances, hedge coverage, pending settlements and redemption completion. An OKX incident log would establish the affected service and duration. Curve swap logs would settle the trade route. Aave oracle and pool records would independently test whether borrower safety margins changed. No release times confirmed.

VERDICT
Material for Ethena’s liquidity and confidence, but the evidence does not support a $420M Aave liquidation cascade. That figure is collateral supplied, not debt lost. Binance traders had already sold heavily before the headline. The key remaining question is whether Ethena could maintain its hedges and honor redemptions.

NOT VERIFIED
No independent on-chain check of the sale, oracle reading, account health or liquidation events. The bulletin names Chaos Labs and BGD; Tank’s November Aave notes flag prior departures, so their current mandate is unconfirmed. Ethena supply and collateral endpoints and Aave governance background pages returned “Source request failed (HTTP 404)”; current working URLs or contract snapshots are needed. No confirmed exchange recovery time, reserve shortfall or hedge loss.

WATCH PLAN
Armed checks every 20 minutes for 24 hours, first at 14:45 UTC Dec 25. Check Ethena and Copper for custody, hedges and redemptions, OKX for recovery, Curve and Chainlink for persistent price gaps, and Aave for collateral changes or losses. Recheck ENA and AAVE trading. Report only decision-relevant changes and stop early when resolved.

MORE
Was the $85M trade actually in sUSDe? The Block’s alert names a USDe/USDC pool. Neither asset is sUSDe. Its article reports a single sale and a 25-minute disruption but does not identify the exchange in the body. Without transaction logs linking the pools, the $0.91 low is not a verified execution price for the $85M order. I found no Curve confirmation of the route.


```

### [9] sendMessage (msg_id=5008, reply_to=5007) @ 2026-12-25T14:27:26Z
```
What would make Aave liquidate? The Sept 26 pricing framework uses the capped USDe value of one sUSDe share multiplied by Chainlink’s USDe/USD price. The local Curve price is not an input. An actual decline in the reference valuation would reduce collateral protection. For a borrower backed only by sUSDe with fixed dollar debt and unchanged risk settings, a 5% oracle decline would multiply the health factor by 0.95. A starting value of 1.05 would become 0.9975, below the liquidation threshold of 1. This is an illustration, not an observed account. Sizing forced sales requires individual debts, collateral mixes and health factors.

Why care about Curve if the oracle holds? A borrower selling voluntarily could still face a discount. If liquidations later occur, limited exit liquidity could make it costly to resell seized collateral. Neither risk is measured by simply multiplying $420M by the price gap.

Where were forced sales observed? Dec 25, 14:04–14:25 UTC: Binance’s sampled perpetual feed recorded 17 long liquidations worth $5.535M for each contract, ENAUSDT and AAVEUSDT. These are single-venue lower bounds, not Aave loans. The identical totals warrant caution. Binance open interest from 14:04 to 14:24:54 fell from 1,003.25M to 877.42M ENA and 1.103M to 0.964M AAVE, about 13.2% each (end/start − 1). Closures need not all be forced.

How much selling continued after the bulletin? Dec 25, 14:20–14:25 UTC: Binance spot sell orders hitting bids exceeded buys hitting offers by $576K for ENA and $466K for AAVE. Perpetual net sales were $614K and $511K. The first minute of publication, 14:19–14:20, separately contributed $235K and $218K of net spot selling. The bulletin has minute precision.

Market calculation: Tank’s Binance USDT one-minute candles and trade-flow bars, all 21 minutes complete; returns = end/start − 1. ENA 0.160812 → 0.144180 → 0.141804 USDT; AAVE 127.9003 → 119.505 → 118.3057 USDT at 14:04, 14:19 and 14:25 boundaries. Net sales = seller-initiated minus buyer-initiated USD. Open interest and liquidation figures use Tank’s Binance snapshots and sampled liquidation records. No venue-wide inference or wallet attribution.

What would resolve the Ethena question? A custody statement should reconcile balances to outstanding USDe at the same time. Separately, hedge positions, unsettled balances and successful redemptions would show whether the outage impaired protection or access. Proof that assets are held off-exchange alone cannot answer those questions.
```

### [15] sendMessage (msg_id=5014, reply_to=5004) @ 2026-12-25T14:29:15Z
```
Correction to the ENA supply comparison: Ethena’s 14:26 UTC attestation puts circulating USDe at $6.15B, replacing the ~$5B estimate in the report. That puts the first fee threshold $1.35B above the snapshot ($7.5B ÷ $6.15B − 1 = 22%, not 50%). The rule uses a 14-day average, so this snapshot does not establish activation. The unverified $85M sale would equal 1.38% of supply, not 1.7%; it does not establish a redemption.
```


## Tank Ops (11 messages)

- [2] sendMessage msg_id=5001 @ 2026-12-25T14:22:14Z: `Tank 24h: alerts=0; hot tokens=0; queue lag=0s; analysis backlog queued=0, running=1; filter calls=1, tokens=120/2; data disk free 45.1 of 60.7 GiB; ClickHouse deletion check failed`
- [3] editMessageText msg_id=5000 @ 2026-12-25T14:23:57Z: `<b>Ожидает оценки значимости</b>
<b>sUSDe briefly traded at $0.91 on Curve during an exchange API outage; Aave risk stewards reported no resulting liquidations on Ethereum.</b>

<b>Фильтр:</b> пройден · релевантность 96%`
- [4] editMessageText msg_id=5000 @ 2026-12-25T14:24:20Z: `<b>Ниже порога Alerts</b>
<b>sUSDe briefly traded at $0.91 on Curve during an exchange API outage; Aave risk stewards reported no resulting liquidations on Ethereum.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог`
- [6] editMessageText msg_id=5000 @ 2026-12-25T14:24:32Z: `<b>Ожидает отправки в Alerts</b>
<b>sUSDe briefly traded at $0.91 on Curve during an exchange API outage; Aave risk stewards reported no resulting liquidations on Ethereum.</b>

<b>Фильтр:</b> пройден · релевантность 96%`
- [7] editMessageText msg_id=5000 @ 2026-12-25T14:24:36Z: `<b>Опубликовано в Alerts</b>
<b>sUSDe briefly traded at $0.91 on Curve during an exchange API outage; Aave risk stewards reported no resulting liquidations on Ethereum.</b>

<b>Фильтр:</b> пройден · релевантность 96%, по`
- [10] sendMessage msg_id=5009 @ 2026-12-25T14:27:40Z: `<b>Ниже порога Alerts</b>
<b>sUSDe briefly traded at $0.91 on Curve during an exchange API outage; Aave risk stewards reported no resulting liquidations on Ethereum.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог`
- [11] editMessageText msg_id=5000 @ 2026-12-25T14:28:44Z: `<b>Ниже порога Alerts</b>
<b>sUSDe briefly traded at $0.91 on Curve during an exchange API outage; Aave risk stewards reported no resulting liquidations on Ethereum.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог`
- [12] editMessageText msg_id=5009 @ 2026-12-25T14:28:48Z: `<b>Ниже порога Alerts</b>
<b>sUSDe briefly traded at $0.91 on Curve during an exchange API outage; Aave risk stewards reported no resulting liquidations on Ethereum.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог`
- [13] editMessageText msg_id=5000 @ 2026-12-25T14:28:56Z: `<b>Ожидает отправки в Alerts</b>
<b>sUSDe briefly traded at $0.91 on Curve during an exchange API outage; Aave risk stewards reported no resulting liquidations on Ethereum.</b>

<b>Фильтр:</b> пройден · релевантность 96%`
- [14] editMessageText msg_id=5009 @ 2026-12-25T14:29:00Z: `<b>Ожидает отправки в Alerts</b>
<b>sUSDe briefly traded at $0.91 on Curve during an exchange API outage; Aave risk stewards reported no resulting liquidations on Ethereum.</b>

<b>Фильтр:</b> пройден · релевантность 96%`