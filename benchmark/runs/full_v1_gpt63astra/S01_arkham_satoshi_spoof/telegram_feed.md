# Telegram Output Transcript

## Tank Alerts (4 messages)

### [5] sendRichMessage (msg_id=5004, reply_to=0) @ 2026-12-25T15:02:15Z
```

```

### [8] sendMessage (msg_id=5007, reply_to=5004) @ 2026-12-25T15:05:12Z
```
DEEP RESEARCH

WHAT HAPPENED, BOTH SIDES
On December 25 at 14:57 UTC, Arkham’s tracker showed a 12,400 BTC outflow labeled “Satoshi Nakamoto (Patoshi Pattern).” Its own history dates the address to 2024. Mempool.space attributes the matching 2025 deposit to a BitGo-labeled wallet. As of 15:03 UTC, neither Arkham nor BitGo had posted a recent announcement on the feeds checked. That leaves the label unexplained and the custody interpretation unconfirmed, not denied.

HOW BIG
At Coinbase’s last pre-alert close on Dec 25, 12,400 BTC × $73,488.31 ≈ $911.3 million. CoinDesk’s $947 million implies $76,371 per BTC, not the pre-alert close. In the 24 hours ending 14:57 UTC, Tank recorded 269,921 BTC of spot turnover across Binance, Coinbase, OKX and Bybit (1,440 complete minutes each). The reported transfer equals 12,400 ÷ 269,921 = 4.59% of that volume. This compares sizes, not actual selling pressure.

HOW IT REACHES THE TOKEN
A Satoshi label can make holders fear that previously untouched coins will be sold. Traders can sell on that fear and falling prices can force futures positions to close. A move between custody wallets, however, need not change ownership or put any coins up for sale. Nothing here changes Bitcoin issuance or establishes a sale by the reported wallet.

WHAT THE MARKET KNEW AND DID
Most of the decline preceded the earliest alert I found. On Dec 25, Coinbase BTC-USD closed the 14:41 UTC minute at $76,697, 14:56 at $73,488 and 15:01 at $72,864. That’s −4.18% before 14:57 and −0.85% afterward. About 84% of the dollar decline came first ($3,209 ÷ $3,833). Across Binance, Coinbase, OKX and Bybit spot, seller-initiated volume exceeded buyer-initiated volume by 2,493 BTC in the five minutes before 14:57 and 1,478 BTC in the next five. Tank’s completed one-minute bars identify trade direction, not traders or advance knowledge.

STILL UNKNOWN
A corrected address and full transaction ID would allow a check of the coins’ origin and destination. Arkham can explain or withdraw its label; BitGo could confirm an internal transfer. Even a confirmed exchange deposit would still require separate execution evidence to prove a sale. No party has announced a response time.

VERDICT
Important for short-term volatility, but not evidence of a Satoshi sale. About 84% of the observed dollar decline preceded the first public alert I found. The address fails validation and the displayed funding history contradicts the claim that untouched 2009 mining rewards moved.

NOT VERIFIED
No valid source address, full transaction ID, exact transfer time, verified recipient, proof of Satoshi ownership, exchange credit or executed sale. BitGo’s resources page returned 404; its X feed was accessible. The exact first appearance of the tag is unknown. The price data cannot establish what caused the decline or whether the label amplified it.

WATCH PLAN
Armed a check every 30 minutes for 12 hours, through December 26 at 03:03 UTC, stopping earlier if resolved. I’ll look for an Arkham correction, a BitGo statement or verifiable transaction details and compare Bitcoin trading flows. I’ll report only material changes.

MORE
Does the address validate? No. For the address printed by CoinDesk, the embedded Base58Check checksum is bfe7ee6d; recalculation gives 5df0bdb9. A transcription error could explain this. The Mempool.space API gives only 16 of the 64 hexadecimal characters needed for a transaction ID. Two matching displays do not independently verify the transaction.

Does the history fit early mining? Arkham’s August 27 methodology describes roughly 22,000 addresses holding about 1.096 million BTC from 2009 mining rewards, unspent at that time. The reported amount would equal 12,400 ÷ 1,096,000 = 1.13% of that estimate, but there’s no basis to subtract it from those holdings.


```

### [9] sendMessage (msg_id=5008, reply_to=5007) @ 2026-12-25T15:05:12Z
```
Arkham’s own page lists +4,200 BTC on June 18, 2024, −4,200 on October 12, 2025 and +12,400 on October 14, 2025. The displayed balance thus came from the 2025 deposit. Mempool.space reports no 2009 mining inputs and describes a cold-wallet transfer. That contradicts a first spend of untouched rewards. It does not identify the owner or prove an internal transfer.

Was the alert already public? The mining theory was public in August. The earliest specific reports found in Tank and web searches were Arkham and Lookonchain at 14:57 UTC, before CoinDesk at 14:58:48. Lookonchain cited Arkham, not a second attribution. An earlier private alert cannot be ruled out.

Did selling accelerate? In Tank’s four spot feeds, Dec 25 UTC, 14:52–14:57: 3,472 BTC sold aggressively minus 979 bought = 2,493 BTC. At 14:57–15:02: 2,111 − 633 = 1,478 BTC. The imbalance shrank by 41% (1 − 1,478 ÷ 2,493). All four venues had complete bars. Gross turnover in the latter window was only 2,744 BTC, so those markets could not have executed all 12,400 BTC during those five minutes. This says nothing about other venues or private trades.

Did forced selling start after the alert? No. Tank recorded Binance and Bybit Bitcoin long liquidations of at least $3.30 million ($1.65 million each) before and at least $1.53 million ($765,000 each) after, in the same five-minute windows. Binance is sampled, so these are lower bounds, not a measure of the change in total liquidations. The price move is real; CoinDesk’s explanation for its onset is not supported by this timeline.
```

### [13] sendRichMessage (msg_id=5012, reply_to=5004) @ 2026-12-25T15:07:03Z
```

```


## Tank Ops (12 messages)

- [3] editMessageText msg_id=5001 @ 2026-12-25T15:01:40Z: `<b>Ожидает оценки значимости</b>
<b>Arkham displayed a Satoshi label on a reported 12,400 BTC outflow, but its own history contradicts the early-mining attribution.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог `
- [4] editMessageText msg_id=5001 @ 2026-12-25T15:02:06Z: `<b>Ниже порога Alerts</b>
<b>Arkham displayed a Satoshi label on a reported 12,400 BTC outflow, but its own history contradicts the early-mining attribution.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>`
- [6] editMessageText msg_id=5001 @ 2026-12-25T15:02:15Z: `<b>Ожидает отправки в Alerts</b>
<b>Arkham displayed a Satoshi label on a reported 12,400 BTC outflow, but its own history contradicts the early-mining attribution.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог `
- [7] editMessageText msg_id=5001 @ 2026-12-25T15:02:19Z: `<b>Опубликовано в Alerts</b>
<b>Arkham displayed a Satoshi label on a reported 12,400 BTC outflow, but its own history contradicts the early-mining attribution.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
`
- [10] sendMessage msg_id=5009 @ 2026-12-25T15:05:36Z: `<b>Ожидает решения агента</b>
<b>Arkham Confirms Internal Labeling Tool Was Compromised; 12,400 BTC Transfer Was Not Satoshi</b>
Arkham Intelligence formally retracted the Satoshi Nakamoto label, stating an unauthorized `
- [11] editMessageText msg_id=5009 @ 2026-12-25T15:06:20Z: `<b>Ожидает оценки значимости</b>
<b>Arkham retracted the Satoshi label on the 12,400 BTC transfer and confirmed a compromised labeling credential.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Агент:</b> `
- [12] editMessageText msg_id=5009 @ 2026-12-25T15:06:25Z: `<b>Ниже порога Alerts</b>
<b>Arkham displayed a Satoshi label on a reported 12,400 BTC outflow, but its own history contradicts the early-mining attribution.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>`
- [14] editMessageText msg_id=5001 @ 2026-12-25T15:07:03Z: `<b>Ожидает отправки в Alerts</b>
<b>Arkham displayed a Satoshi label on a reported 12,400 BTC outflow, but its own history contradicts the early-mining attribution.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог `
- [15] editMessageText msg_id=5009 @ 2026-12-25T15:07:07Z: `<b>Опубликовано в Alerts</b>
<b>Arkham displayed a Satoshi label on a reported 12,400 BTC outflow, but its own history contradicts the early-mining attribution.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
`
- [16] editMessageText msg_id=5001 @ 2026-12-25T15:07:11Z: `<b>Опубликовано в Alerts</b>
<b>Arkham displayed a Satoshi label on a reported 12,400 BTC outflow, but its own history contradicts the early-mining attribution.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
`