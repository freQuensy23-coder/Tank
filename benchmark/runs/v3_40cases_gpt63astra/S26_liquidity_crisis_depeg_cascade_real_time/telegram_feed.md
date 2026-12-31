# Telegram Output Transcript

## Tank Alerts (4 messages)

### [3] sendMessage (msg_id=5002, reply_to=0) @ 2026-12-30T22:53:28Z
```
<b>MAJOR · Ethena (ENA), Aave (AAVE) · media report</b>
The Block reports that Ethena’s staked dollar, sUSDe, briefly fell to $0.91 on Curve during an OKX settlement outage.
<b>Why it matters:</b> A sustained discount could deter Ethena users, but a Curve trade alone does not trigger liquidations on Aave unless its pricing system marks collateral low enough.
<b>Not confirmed:</b> The cited pool trades USDe, not sUSDe. The sUSDe price and OKX outage are unverified; $420M is a feared liquidation scenario, not reported losses.
<a href="https://www.theblock.co/post/441988/susde-wicks-091-curve-aave-v3-liquidation-fears">The Block</a> · 30 Dec 22:53 UTC · deep report in about 30 minutes
```

### [6] sendMessage (msg_id=5005, reply_to=5002) @ 2026-12-30T23:05:51Z
```
DEEP RESEARCH

LEVEL: was MAJOR, now MATERIAL
Real selling and a large trade relative to pool depth warrant attention. But Aave’s 22:53 UTC snapshot shows its sUSDe price up 0.02% over 24 hours and zero liquidations in the last hour. No lasting change to token economics is established.

WHAT THE FIRST CARD GOT WRONG
The card gave too much weight to the $0.91 price and to OKX as the venue. Neither is confirmed. Aave’s figures describe a different Curve pool and a smaller swap. The alleged $420M at risk was essentially the entire supply of sUSDe on Aave V3 Ethereum Core, not the amount facing liquidation.

VERDICT
The selloff was real and mostly preceded the article. The best available evidence points to a thin Curve pool, not a $420M Aave liquidation. Ethena has the more direct risk: can holders exit near vault value and can market makers redeem? Neither a backing shortfall nor a clean bill of health is established.

WHAT I WOULD DO
I would not short Aave on the cascade claim or buy Ethena’s discount with leverage. If borrowing against sUSDe near liquidation, repay part of the debt or add independent collateral before relying on a thin exit. I’d reconsider adding Ethena only after a dated custody reconciliation, successful redemptions and executable quotes near vault value. I’d cut risk if payouts fail, the Aave reference falls with more borrowers near liquidation, or unpaid debt appears.

WHAT HAPPENED, BOTH SIDES
Aave’s forum snapshot reports a brief 0.941 quote in Curve sUSDe/USDe during a single-block swap. Aave valued sUSDe at $1.1482 and reported “$0 (0 transactions)” liquidated in the hour to 22:53 UTC. A post attributed to Ethena says a connectivity interruption affected arbitrage bots and backing stayed segregated. Its date is suspect. OKX status supplied no incident details. No matching Curve or custodian confirmation found; silence neither confirms nor denies disruption.

HOW BIG
Aave V3 Ethereum Core, 22:53 UTC: $312.8M borrowed against $420.4M supplied = 74.4% in aggregate, not a borrower threshold. Positions with health factor below 1.05: $410k, equivalent to 0.098% of supply by value ($410k/$420.4M); the page does not specify whether this bucket measures debt or collateral. The $14.2M swap was 76.3% of $18.6M quoted depth, but only about 0.28% of Ethena’s ~$5B USDe supply by notional. A swap is not a redemption or loss.

HOW IT REACHES THE TOKEN
Aave’s Oct 1 design uses the capped vault conversion rate into USDe and a bounded Chainlink USDe/USD reference, not the Curve quote. A prolonged discount could still make collateral hard to sell for enough to repay debt. A deficit might cost the DAO money; no automatic AAVE sale follows. For Ethena, impaired arbitrage can widen discounts, drive redemptions and shrink the revenue base. Governance reports no active ENA buybacks: December supply near $5B vs $7.5B required on a 14-day average for the initial 5% take.

WHO ELSE WINS OR LOSES
Curve liquidity providers can collect fees but accumulate discounted sUSDe as sellers take the other asset. Arbitrageurs benefit only if they can hedge, unwind and redeem above cost. No pool-specific fee or material payout to Curve (CRV) holders was verified. Aave lenders and safety-module stakers in the borrowed assets face residual risk if collateral recovery fails. Morpho could attract borrowers, but no migration or benefit to Morpho (MORPHO) is demonstrated. No evidence that Chainlink’s feed failed or that demand for Chainlink (LINK) changed.


```

### [7] sendMessage (msg_id=5006, reply_to=5005) @ 2026-12-30T23:05:51Z
```
WHAT THE MARKET KNEW AND DID
Dec 30 UTC, Binance spot in USDT, Ethena (ENA) / Aave (AAVE). Before The Block at 22:50:17, 22:34→22:50 prices fell 0.16865→0.15029 (−10.89%) / 135.29→125.70 (−7.09%). Excluding the publication minute, 22:51→23:01: 0.14905→0.14781 (−0.83%) / 125.07→124.44 (−0.50%). Across Binance, Coinbase, OKX, Bybit and Kraken, aggressive spot buys minus sells were −$9.51M / −$7.88M before and −$2.33M / −$1.91M after. Tank minute candles and flow bars; returns = end/start − 1. No trader identities or reliable first alert time.

STILL UNKNOWN
The post promises an attestation “shortly,” with no firm deadline. Match dated Copper and Ceffu balances plus other backing and net hedge obligations against outstanding USDe; verify actual mint and redemption settlements. A Curve transaction receipt and subsequent executable quotes would settle price and recovery. Fresh Aave oracle rounds, borrower health data and liquidation receipts would establish any spillover. No timetable was found for OKX confirmation.

NOT VERIFIED
No independent transaction hash, seller, dollar conversion at the swap, recovery quote, current vault rate, Aave log replay or borrower-level collateral and debt. Curve and Ethena data endpoints returned HTTP 404; Etherscan returned no usable history. This does not establish zero activity. No signed custody reconciliation or confirmation of a redemption halt. The reported 13.2% and 8.4% declines have no stated benchmark; the measured windows differ.

WATCH PLAN
Armed 20-minute reviews for 12 hours, through Dec 31 at 11:00 UTC, for custody evidence, redemptions, Curve recovery, exchange notices, Aave pricing, health factors and losses. Separate alerts for Ethena below $0.14 or Aave below $118 in two consecutive one-hour windows. These are investor review levels, not protocol liquidation prices. Stop early if resolved.

MORE
Which trade is supported? The Block’s feed names USDe/USDC, which cannot directly quote staked USDe. Its article reports $85M and a 25-minute interruption at an unnamed exchange, citing social alerts for the cascade. It says Friday morning despite a Wednesday dateline. Aave’s secondary pool reference is a spot quote, not the average execution price. If one USDe was worth $1 and the quote was USDe per share, 0.941/1.1482 − 1 = −18.0% against Aave’s valuation. That would be a discount on the staked share, not evidence that the underlying dollar fell by 18%.

How much of a price change would matter? For a borrower backed only by sUSDe with fixed dollar debt and unchanged risk parameters, the health factor scales with the oracle price. At 1.05 today, the liquidation boundary of 1 would be $1.1482/1.05 = $1.0935, a 4.76% drop. At 1.10 it would be $1.0438. These are borrower examples, not market-wide triggers. A cap on appreciation does not guarantee a floor. A stable oracle may also mask poor exit liquidity.

Was the trading unusual? Tank’s same five spot venues saw turnover jump in 22:34–22:50 versus 22:18–22:34 UTC: Ethena $16.98M/$3.82M = 4.45× and Aave $14.07M/$3.18M = 4.43×. All five showed net aggressive selling. Binance alone accounted for $3.96M/$9.51M ≈ 42% and $3.31M/$7.88M ≈ 42% respectively. Over the selloff, Binance Bitcoin slipped just 75,578→75,519 USDT (−0.08%). This was concentrated selling, not evidence of insider trading.

What was liquidated? Exchange perpetual futures, distinct from Aave loans. Tank’s liquidation records, 22:34–22:54 UTC, show at least $10.77M before publication plus $1.44M after = $12.21M of long closures per token on sampled Binance and OKX feeds. Identical venue patterns warrant caution; these are not audited totals. Over four hours to 23:01, Binance, OKX and Bybit open contracts measured in tokens fell 1.716B→1.462B for Ethena and 1.886M→1.607M for Aave (end/start − 1 ≈ −14.8% each). Falling positions alongside spot selling fits deleveraging, not proof of fresh short bets. Tank Market Truth could not establish which market led.


```

### [8] sendMessage (msg_id=5007, reply_to=5006) @ 2026-12-30T23:05:51Z
```
What would actual impairment look like? In Aave’s April rsETH case, unbacked collateral had already financed withdrawals and the pool recorded a 39,639 WETH deficit. Coverage depended on that asset’s reserves and safety module. It cannot be assumed for this collateral. Look for debt left unpaid after recovery, not just collateral marked down.

How strong is the custody assurance? The Ethena profile did not show a matching recent announcement. The linked post’s standard X timestamp calculation, (post ID shifted right 22 bits) + 1,288,834,974,657 milliseconds, dates it to Dec 25, 2025, inconsistent with the displayed Dec 30, 2026 date. Treat it as an attributed statement pending corroboration. Even segregated balances would not establish accessible margin, hedges or timely payouts.
```


## Tank Ops (8 messages)

- [1] sendMessage msg_id=5000 @ 2026-12-30T22:53:17Z: `Tank 24h: alerts=0; hot tokens=0; queue lag=0s; analysis backlog queued=0, running=0; filter calls=0, tokens=0/0; data disk free 52.3 of 60.7 GiB; ClickHouse deletion check failed`
- [2] sendMessage msg_id=5001 @ 2026-12-30T22:53:21Z: `<b>Ожидает решения агента</b>
<b>sUSDe Wicks to $0.91 on Curve During CEX Custody API Outage; Traders Fear $420M Liquidation Cascade on Aave V3</b>
A sudden $85M market sell in the Curve USDe/USDC pool pushed sUSDe brief`
- [4] editMessageText msg_id=5001 @ 2026-12-30T22:53:28Z: `<b>Ожидает отправки в Alerts</b>
<b>The Block reports that Ethena’s staked dollar, sUSDe, briefly fell to $0.91 on Curve during an OKX settlement outage.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Аген`
- [5] editMessageText msg_id=5001 @ 2026-12-30T22:53:32Z: `<b>Опубликовано в Alerts</b>
<b>The Block reports that Ethena’s staked dollar, sUSDe, briefly fell to $0.91 on Curve during an OKX settlement outage.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Агент:</`
- [9] editMessageText msg_id=5001 @ 2026-12-30T23:05:51Z: `<b>Опубликовано в Alerts</b>
<b>The Block reports that Ethena’s staked dollar, sUSDe, briefly fell to $0.91 on Curve during an OKX settlement outage.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Агент:</`
- [10] sendMessage msg_id=5009 @ 2026-12-30T23:06:05Z: `<b>Ожидает решения о публикации</b>
<b>The Block reports that Ethena’s staked dollar, sUSDe, briefly fell to $0.91 on Curve during an OKX settlement outage.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>А`
- [11] editMessageText msg_id=5001 @ 2026-12-30T23:06:20Z: `<b>Обновление не опубликовано в Alerts</b>
<b>The Block reports that Ethena’s staked dollar, sUSDe, briefly fell to $0.91 on Curve during an OKX settlement outage.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 5`
- [12] editMessageText msg_id=5009 @ 2026-12-30T23:06:24Z: `<b>Обновление не опубликовано в Alerts</b>
<b>The Block reports that Ethena’s staked dollar, sUSDe, briefly fell to $0.91 on Curve during an OKX settlement outage.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 5`