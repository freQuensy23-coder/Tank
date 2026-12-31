# Telegram Output Transcript

## Tank Alerts (4 messages)

### [4] sendMessage (msg_id=5003, reply_to=0) @ 2026-12-30T21:40:57Z
```
<b>MAJOR · Bitcoin (BTC) · media report</b>
CoinDesk reports that Arkham flagged a 12,400 BTC transfer from a Bitcoin address it attributed to Satoshi Nakamoto.
<b>Why it matters:</b> If the attribution holds, holders may rethink how much early Bitcoin could come up for sale, but a transfer alone does not establish a sale.
<b>Not confirmed:</b> No transaction ID or direct Arkham confirmation; Satoshi ownership, any sale and the link to the price drop are unverified.
<a href="https://www.coindesk.com/markets/2026/12/30/arkham-flags-12400-btc-satoshi-patoshi-labeled-wallet/">CoinDesk</a> · 30 Dec 21:40 UTC · deep report in about 30 minutes
```

### [7] sendMessage (msg_id=5006, reply_to=5003) @ 2026-12-30T21:47:41Z
```
DEEP RESEARCH

LEVEL: was MAJOR, now MATERIAL
The evidence supports a misleading wallet label during a sharp selloff, not a change in Bitcoin’s available supply. The immediate risk matters: open positions on three futures venues shrank by 14.9% in 18 minutes.

WHAT THE FIRST CARD GOT WRONG
The first card gave the Satoshi link too much weight. Arkham did display the label, but the address as printed fails Bitcoin’s checksum. Even the displayed history shows recent funding and a prior spend, not untouched mining rewards from 2009.

VERDICT
The selling is real. A Satoshi sale is not established, and the reported wallet history directly contradicts the dormant-miner story. The evidence points to near-term trading risk, not a reason to count Satoshi’s estimated holdings as new supply.

WHAT I WOULD DO
I would keep an unleveraged core holding, cut leverage if another sharp drop would force a sale, and neither short the label nor buy the dip on a presumed correction. Below $72,100 with persistent spot selling I’d reduce trading exposure. I’d consider adding only after a correction and broad buying above $73,880, roughly halfway back from $72,131 to $75,631. A reproducible spend of original 2009 rewards followed by transfers to verified exchange addresses would overturn the custody interpretation and warrant reassessing supply risk.

WHAT HAPPENED, BOTH SIDES
Arkham’s explorer showed “Satoshi Nakamoto (Patoshi Pattern)” and a 12,400 BTC outflow. Lookonchain repeated that label, not a separate ownership check. As of 21:46 UTC, neither Arkham nor BitGo, a possible prior custodian, had posted an explanation in the feeds checked. Neither sender nor recipient is authenticated. Silence confirms neither a Satoshi link nor an internal custody move.

HOW BIG
At Binance’s 21:38 minute close, 12,400 × $72,131.17 ≈ $894.4m, not proceeds. The headline’s $947m fits 12,400 × $76,400, CoinGecko’s undated price. Its supply estimate gives 12,400 / 20.11m = 0.0617%. Tank’s five spot tickers at 21:42 UTC give 12,400 / 461,659 BTC = 2.69% of 24h turnover. At 21:41, $894.4m / $277.5m of bids within 1% on those venues = 3.22×. That measures hypothetical immediate sale size, not expected price impact.

HOW IT REACHES THE TOKEN
A Satoshi label can prompt holders to hedge or sell if they think previously dormant coins are becoming available. Falling prices can then force leveraged longs to sell. That channel fits the trading data but the timing does not establish cause. Moving existing Bitcoin creates no coins. Even a confirmed transfer between wallets could leave ownership unchanged. An exchange deposit would make selling easier, not prove execution.

WHO ELSE WINS OR LOSES
Leveraged Bitcoin longs suffered forced closures. Binance, Bybit, OKX and Hyperliquid handled trading and may earn fees, but the incremental fees and any benefit to their token holders are not established. A labeling error could hurt Arkham’s credibility; there is no demonstrated change in demand for its token. No evidence that BitGo lost client funds or that a competing custodian gained them.

WHAT THE MARKET KNEW AND DID
Dec 30 UTC, Tank minute candles and trades on Binance, Coinbase, OKX, Bybit and Kraken. Spot taker buys minus sells were nearly flat at 21:00–21:19 (+19 BTC). At 21:20–21:37, before CoinDesk’s 21:38:45 article, Binance Bitcoin fell 4.29% ($72,337/$75,578 − 1). All five had net selling: 3,681 bought − 12,774 sold ≈ −9,092 BTC before rounding. Binance and Coinbase accounted for −3,848 and −2,000 BTC. Excluding the publication minute, 21:39–21:45 saw 623 − 1,870 = −1,247 BTC but closes held at $72,131. Buyers may be absorbing sales; identical closes also warrant caution. No trader identities or reliable first alert time.


```

### [9] sendMessage (msg_id=5008, reply_to=5006) @ 2026-12-30T21:47:41Z
```
STILL UNKNOWN
Arkham can explain or remove the label at any time; no deadline is announced. A corrected address and full transaction ID would let us check the outputs spent against the original mining blocks and follow the recipient. Even then, proving a sale needs exchange or counterparty evidence. Ownership may remain unknown indefinitely.

NOT VERIFIED
No full transaction, valid replacement address, complete destination or independently checked block inclusion. The abbreviated transaction and block lookup requests returned HTTP 404. Bitcoin exchange inventory is unavailable in Tank. No confirmed owner, exchange deposit, trade by this wallet, official correction or first alert timestamp. No independently checked historical false-label comparison. The exact cause of the selloff remains unresolved.

WATCH PLAN
Armed 12 hours of checks every 30 minutes for an Arkham correction, BitGo statement, reproducible transaction, destination and changes in selling or open positions. Two one-shot Bitcoin alerts require consecutive closes: two hourly closes below $72,100, just below the Binance low of $72,102, or two 15-minute closes at or above $73,880. Stop on resolution.

MORE
Does this fit Arkham’s own definition? Arkham’s September methodology describes roughly 22,000 early 2009 mining addresses holding about 1.096 million BTC with no subsequent activity. This is a pattern-based attribution, not proof of anyone’s identity. The reported sum would be 12,400 / 1,096,000 = 1.13% of that estimate. There is no basis to treat the rest as newly available.

What is the alternative explanation? Mempool’s five entries show 0.001 and 4,200 BTC received June 18, 2024; 4,200 BTC sent Oct 12, 2025; 12,400 BTC received Oct 14, 2025; and the reported outflow. It lists zero mining reward inputs. Both October transfers involve 3FZb…tZc5, a 2-of-3 multisignature address with 1,482 transactions and a community tag for BitGo cold storage. This fits custody rotation better than a first spend by an early miner. The tag is on the earlier counterparty, not today’s recipient. The displayed single output is 12,400 − 20,000/100,000,000 = 12,399.9998 BTC after fees. The word ‘custody’ in a shortened destination proves nothing.

Can the explorer records be reproduced? Decoding the exact address on Arkham and CoinDesk gives checksum bfe7ee6d. Double SHA-256 of the preceding 21 bytes gives 5df0bdb9 as the required first four bytes, checked separately with Python and OpenSSL. Both older counterparties pass the same test. A transcription error remains possible. Mempool’s API and Blockstream both show −12,400 BTC in block 929,410 but return only 9f4e2a8c1b7d3a19, 16 of 64 hex characters. Their October funding ID starts 4c8a, versus 4c1b on Arkham. Mempool’s page is dated Dec 20 while the API dates the spend Dec 30. Agreement on the amount is not independent validation.

How unusual was the fall? Binance Bitcoin minute closes at 21:21 and 21:38 give $72,131 / $75,631 − 1 = −4.63%, versus CoinDesk’s 4.9% over an unspecified interval. The worst of 10,063 overlapping 17-minute returns over the preceding seven days ending 21:19 was $73,881 / $75,270 − 1 = −1.84% (Tank candles). Binance Ether rose 0.13% over the 21:20–21:37 bars ($1,924.66 / $1,922.12 − 1), suggesting Bitcoin-specific pressure. No comparable earlier attribution surfaced in Tank’s 90-day search.

Were futures driving it? Tank’s complete 21:20–21:37 perpetual trade bars for Binance, OKX, Bybit and Hyperliquid show 3,170 − 12,384 = −9,214 BTC in aggressive flow. That is separate from spot, not additional coins sold. No reliable first mover. On Binance, OKX and Bybit, open interest measured in BTC fell from 112,144 at 21:20 to 95,410 at 21:38 (95,410 / 112,144 − 1 = −14.92%) and was unchanged at 21:45. Each venue’s estimated eight-hour funding went from +0.01% to −0.04% at 21:21, then −0.03% by 21:45. These are estimates, not payments.


```

### [10] sendMessage (msg_id=5009, reply_to=5008) @ 2026-12-30T21:47:41Z
```
Was $180 million liquidated? Cointelegraph reports more than that. Tank’s Bitcoin feeds from 21:20 to 21:40 UTC show $5.715m on Bybit plus at least $5.715m each on Binance and OKX = at least $17.145m of long liquidations. The latter two feeds are sampled. The larger total cannot be verified or ruled out from these feeds; closing positions voluntarily also reduces open interest.
```


## Tank Ops (12 messages)

- [3] editMessageText msg_id=5001 @ 2026-12-30T21:40:52Z: `<b>Ожидает решения агента</b>
<b>Bitcoin Drops Nearly 5% After Arkham Flags 12,400 BTC Move From &#x27;Satoshi Nakamoto (Patoshi)&#x27; Labeled Wallet</b>
On-chain tracker Arkham Intelligence triggered a sudden selloff a`
- [5] editMessageText msg_id=5001 @ 2026-12-30T21:40:57Z: `<b>Ожидает отправки в Alerts</b>
<b>CoinDesk reports that Arkham flagged a 12,400 BTC transfer from a Bitcoin address it attributed to Satoshi Nakamoto.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Агент`
- [6] editMessageText msg_id=5001 @ 2026-12-30T21:41:01Z: `<b>Опубликовано в Alerts</b>
<b>CoinDesk reports that Arkham flagged a 12,400 BTC transfer from a Bitcoin address it attributed to Satoshi Nakamoto.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Агент:</b`
- [8] editMessageText msg_id=5001 @ 2026-12-30T21:47:41Z: `<b>Опубликовано в Alerts</b>
<b>CoinDesk reports that Arkham flagged a 12,400 BTC transfer from a Bitcoin address it attributed to Satoshi Nakamoto.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Агент:</b`
- [11] sendMessage msg_id=5010 @ 2026-12-30T21:48:00Z: `<b>В очереди к агенту</b>
<b>Arkham Confirms Internal Labeling Tool Was Compromised; 12,400 BTC Transfer Was Not Satoshi</b>
Arkham Intelligence formally retracted the Satoshi Nakamoto label, stating an unauthorized acto`
- [12] editMessageText msg_id=5010 @ 2026-12-30T21:48:04Z: `<b>Ожидает решения агента</b>
<b>Arkham Confirms Internal Labeling Tool Was Compromised; 12,400 BTC Transfer Was Not Satoshi</b>
Arkham Intelligence formally retracted the Satoshi Nakamoto label, stating an unauthorized `
- [13] editMessageText msg_id=5010 @ 2026-12-30T21:48:11Z: `<b>Ожидает решения о публикации</b>
<b>CoinDesk reports that Arkham flagged a 12,400 BTC transfer from a Bitcoin address it attributed to Satoshi Nakamoto.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Аг`
- [14] editMessageText msg_id=5010 @ 2026-12-30T21:48:15Z: `<b>Анализ не завершён</b>
<b>CoinDesk reports that Arkham flagged a 12,400 BTC transfer from a Bitcoin address it attributed to Satoshi Nakamoto.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Агент:</b> з`
- [15] editMessageText msg_id=5001 @ 2026-12-30T21:48:28Z: `<b>Обновление не опубликовано в Alerts</b>
<b>CoinDesk reports that Arkham flagged a 12,400 BTC transfer from a Bitcoin address it attributed to Satoshi Nakamoto.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50`
- [16] editMessageText msg_id=5010 @ 2026-12-30T21:48:32Z: `<b>Обновление не опубликовано в Alerts</b>
<b>CoinDesk reports that Arkham flagged a 12,400 BTC transfer from a Bitcoin address it attributed to Satoshi Nakamoto.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50`