# Telegram Output Transcript

## Tank Alerts (4 messages)

### [4] sendMessage (msg_id=5003, reply_to=0) @ 2026-12-30T23:09:45Z
```
<b>MAJOR · Morpho (MORPHO) · media report</b>
The Block reports that a misconfigured third-party price feed left a Morpho lending vault with $48 million in bad debt.
<b>Why it matters:</b> Losses could prompt depositors to withdraw and weaken demand for Morpho’s governance token, but the report does not establish that token holders must cover the debt.
<b>Not confirmed:</b> No primary confirmation of the affected vault, the price feed error or the size of the shortfall.
<a href="https://www.theblock.co/post/442340/morpho-48m-bad-debt-vault-oracle/">The Block</a> · 30 Dec 23:09 UTC · deep report in about 30 minutes
```

### [6] sendMessage (msg_id=5005, reply_to=5003) @ 2026-12-30T23:21:43Z
```
DEEP RESEARCH

LEVEL: was MAJOR, now MATERIAL
Downgraded from MAJOR for Morpho (MORPHO). The explorer lists one exposed vault and $0 bad debt across the other 184 markets. The selloff was substantial, but the loss does not automatically pass to token holders.

WHAT THE FIRST CARD GOT WRONG
The first alert gave too much weight to an alleged feed error and too little to who bears the loss. Morpho’s explorer now shows $48.12m of realized bad debt in one lending market, not an unpaid bill for the protocol. It does not establish that someone misconfigured the feed.

VERDICT
Serious for ApexYield depositors, but not evidence of a protocol-wide failure. Morpho’s token sold off before the article. The investment question is whether other lenders used the same feed or depositors start leaving unaffected vaults.

WHAT I WOULD DO
I would stay out of a new leveraged trade at $1.4384. Shorting after a 10.6% drop risks a rebound if the loss stays isolated; buying now assumes selling has stopped. I’d consider a small unleveraged position only above $1.5238, halfway back to $1.6091, with broad spot buying and evidence the feed risk is contained. I’d reduce exposure if another market records related losses, unrelated vaults see sustained withdrawals or the DAO proposes funding a rescue. ApexYield depositors should check redeemable USDC per share before adding funds.

WHAT HAPPENED, BOTH SIDES
Morpho’s explorer showed “Realized Bad Debt: $48,120,000 USDC” against PrivateCreditToken (pCRED) collateral at 23:09 UTC. Only ApexRisk Capital’s ApexYield Curated USDC Vault was allocated. The Block places it on Ethereum and blames a stale price. The explorer identifies a custom ApexOracleAdapter, not why it failed. By 23:20 I found no separate Morpho statement or authenticated curator or feed operator explanation. Neither fault nor compensation is settled.

HOW BIG
At the explorer’s Dec 30 snapshot, $48.12m / $5.42bn locked in Morpho Blue = 0.89%. Using CoinGecko’s circulating supply and the 23:09 Binance close, 703.8m × $1.4384 ≈ $1.012bn market cap; $48.12m / $1.012bn = 4.75%. Against Tank’s five spot venues’ trailing 24-hour tickers at 23:09:56, $48.12m / $133.2m = 36.1%. Neither comparison implies a token sale.

HOW IT REACHES THE TOKEN
Morpho’s rules put the loss on suppliers to that market, including vaults that allocated funds there. They specify no legal or contractual DAO backstop. Holding Morpho (MORPHO) alone creates no obligation to pay. The risk is that depositors lose confidence in curators, withdraw elsewhere and reduce future lending and fee potential. A voluntary treasury rescue would be a separate decision; none appeared on the forum.

WHO ELSE WINS OR LOSES
ApexRisk Capital risks losing mandates. The explorer shows $0 allocated from Gauntlet, Steakhouse, RE7 and Usual vaults. USDC is the loan asset; no Circle reserve loss is shown. No evidence ties Chainlink (LINK) to the custom adapter. Aave (AAVE) and Euler (EUL) could attract deposits, but no migration is verified. During the 18-minute slide, Binance prices barely moved: Aave $130.14 → $130.11, Euler $0.9052 → $0.9039, Bitcoin $75,578 → $75,518. The exchanges handled more trading, but no venue-token benefit is established.

WHAT THE MARKET KNEW AND DID
Dec 30 UTC: the prior digest gave no warning. By 23:09, before The Block’s 23:09:36 release, Binance spot had fallen $1.6091 → $1.4384 (−10.61%) since 22:51. Across Binance, Coinbase, OKX, Bybit and Kraken, aggressive buys minus sells were $1.079m − $3.813m ≈ −$2.73m. From 23:10–23:20 the price stayed at $1.4384 despite $257k − $771k = −$514k on those venues. Tank minute candles and trade flows exclude the publication minute. No trader identities or first alert timestamp; earlier selling doesn’t prove insider activity.


```

### [8] sendMessage (msg_id=5007, reply_to=5005) @ 2026-12-30T23:21:43Z
```
STILL UNKNOWN
No review or repayment date was announced. The next curator statement and timestamped oracle records should distinguish a stale price from a collateral loss. Full market and vault addresses would allow a check of shared feeds, supplier shares, withdrawals and redemptions. Recovery depends on realizable collateral proceeds and any funded repayment plan, not just a price update.

NOT VERIFIED
I could not independently reproduce the loss from Ethereum logs. The explorer abbreviates the addresses and its link lacks a full 32-byte market ID. Morpho’s API returned HTTP 404 and the chain lookup returned no usable block data. No verified withdrawal totals, independent feed history, reliable wallet attribution, or current fee-recipient read. CoinGecko’s undated $2.08 quote conflicts with spot, so I used its supply only.

WATCH PLAN
Armed 30-minute checks for 24 hours, first at 23:44 UTC Dec 30, for changes in bad debt, other vaults, curator findings, withdrawals, recoveries and DAO funding. Two one-shot alerts require two consecutive hourly readings at or below $1.3665 ($1.4384 × 0.95) or at or above $1.5238 (half the fall recovered). Recheck flows and exposure at either level; stop early if resolved.

MORE
How much could an ApexYield depositor lose? The explorer identifies the only vault, not necessarily the only supplier. Before recoveries, estimate the vault’s loss as $48.12m × its share of market supply when the loss was booked. Divide by vault assets immediately before the loss for the percentage. Neither input is published there. The protocol-wide percentage is not a depositor loss estimate.

Could another market still be exposed? Yes. Separate accounting prevents a transfer of this debt, not independent losses if another lender relies on the same faulty price. Compare the full address of ApexOracleAdapter (0x61c0…88e1) and its upstream feeds across markets. A stale high price could delay liquidation, but proving that requires the last valid update, loan balances, liquidation threshold and executable collateral bids. A low resale price alone could also leave a deficit.

Was the selling unusually large? Tank’s five spot feeds show $4.892m traded in the 18 minutes before 23:09 versus $1.147m in the preceding 18 minutes, or 4.27×. Sellers initiated 2.500m of 3.207m Morpho tokens traded, about 78%. Binance accounted for $1.589m − $0.450m = $1.139m of net aggressive sales; Coinbase accounted for $0.833m − $0.236m = $0.597m. These are trades, not vault withdrawals. Among 12,204 overlapping 18-minute Binance returns from Dec 22 through the start of selling, the worst was −1.95% (Tank minute candles).

Did traders build a large new short position? The evidence favors positions closing overall. From 22:50 to 23:09:32, open contracts measured in Morpho tokens on Binance, OKX and Bybit fell from 37.40m to 31.82m (31.82/37.40 − 1 = −14.9%). New shorts could still have entered. I would not total the liquidation reports: feeds are sampled or incomplete and the venues show identical amounts. After publication, buyers may have absorbed selling, but repeated identical quotes and flows also make the apparent floor unreliable. Source: Tank derivatives readings, liquidation records and spot order books.

Did token holders lose $48.12m of revenue? No such link is established. DefiLlama shows $14.9m of 30-day gross fees, so the loss equals 3.23× that figure. Its holder endpoint repeats the totals but explicitly reports zero daily holder revenue. Dec 16 reporting also found the fee switch off. Gross interest is not a payout or a reserve.

Did the price overshoot? At unchanged circulating supply, ($1.6091 − $1.4384) × 703.8m ≈ $120m of quoted value disappeared, about 2.5× the market deficit. That is neither cash withdrawn nor evidence that the token must rebound. It measures the change in what investors were willing to pay.


```

### [9] sendMessage (msg_id=5008, reply_to=5007) @ 2026-12-30T23:21:43Z
```
Why not assume an Aave-style rescue? Aave’s April incident review identified its own safety module and reserves against a 39,639 Ether deficit. Those funds do not cover Morpho. Aave could earn more interest if displaced deposits are borrowed. For Euler, a deposit shift alone would not demonstrate renewed token purchases: its May governance update reported buybacks paused.
```


## Tank Ops (8 messages)

- [1] sendMessage msg_id=5000 @ 2026-12-30T23:09:36Z: `Tank 24h: alerts=0; hot tokens=0; queue lag=0s; analysis backlog queued=0, running=0; filter calls=0, tokens=0/0; data disk free 52.2 of 60.7 GiB; ClickHouse deletion check failed`
- [2] sendMessage msg_id=5001 @ 2026-12-30T23:09:39Z: `<b>В очереди к агенту</b>
<b>MORPHO Plunges 11% After $48M Bad Debt Hits Morpho Lending Vault Following Oracle Glitch</b>
A misconfigured third-party RWA oracle triggered $48M in unliquidated bad debt inside a Morpho vau`
- [3] editMessageText msg_id=5001 @ 2026-12-30T23:09:43Z: `<b>Ожидает решения агента</b>
<b>MORPHO Plunges 11% After $48M Bad Debt Hits Morpho Lending Vault Following Oracle Glitch</b>
A misconfigured third-party RWA oracle triggered $48M in unliquidated bad debt inside a Morpho`
- [5] editMessageText msg_id=5001 @ 2026-12-30T23:09:47Z: `<b>Опубликовано в Alerts</b>
<b>The Block reports that a misconfigured third-party price feed left a Morpho lending vault with $48 million in bad debt.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Агент:`
- [7] editMessageText msg_id=5001 @ 2026-12-30T23:21:43Z: `<b>Опубликовано в Alerts</b>
<b>The Block reports that a misconfigured third-party price feed left a Morpho lending vault with $48 million in bad debt.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Агент:`
- [10] sendMessage msg_id=5009 @ 2026-12-30T23:21:59Z: `<b>Ожидает решения о публикации</b>
<b>The Block reports that a misconfigured third-party price feed left a Morpho lending vault with $48 million in bad debt.</b>

<b>Фильтр:</b> пропущен
<b>Агент:</b> значимость — сущес`
- [11] editMessageText msg_id=5001 @ 2026-12-30T23:22:17Z: `<b>Ожидает отправки в Alerts</b>
<b>The Block reports that a misconfigured third-party price feed left a Morpho lending vault with $48 million in bad debt.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Аг`
- [12] editMessageText msg_id=5009 @ 2026-12-30T23:22:21Z: `<b>Ожидает отправки в Alerts</b>
<b>The Block reports that a misconfigured third-party price feed left a Morpho lending vault with $48 million in bad debt.</b>

<b>Фильтр:</b> пропущен
<b>Агент:</b> значимость — существе`