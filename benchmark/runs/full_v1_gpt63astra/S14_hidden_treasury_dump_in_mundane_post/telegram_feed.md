# Telegram Output Transcript

## Tank Alerts (3 messages)

### [8] sendRichMessage (msg_id=5007, reply_to=0) @ 2026-12-25T14:07:01Z
```

```

### [11] sendMessage (msg_id=5010, reply_to=5007) @ 2026-12-25T14:10:24Z
```
DEEP RESEARCH

WHAT HAPPENED, BOTH SIDES
Curve’s Appendix B says Swiss Stake and founder affiliates transferred 85M CRV to Wintermute and GSR under a binding 30-day open-market sale mandate for debt due Jan 31, 2027. Sales could start Dec 25 without a lockup. Despite the post’s OTC label, the document explicitly permits spot sales. Wintermute, GSR and Egorov showed no announcements in the prior 24 hours. No separate Swiss Stake release surfaced. Their silence neither confirms the terms nor contradicts Curve.

HOW BIG
Curve’s Dec 25 figures: 85M ÷ 1.586B circulating CRV = 5.36%. At its $0.44 reference, that is $37.4M against an implied $697.84M market cap. Using Binance’s 14:06 UTC close of 0.417306 USDT at dollar parity instead gives $35.47M against $661.85M. Neither figure is realized proceeds. The exchange deposits alone represent 35M × $0.44 = $15.4M at Curve’s reference.

HOW IT REACHES THE TOKEN
The firms can offer existing CRV directly to spot buyers. If orders arrive faster than bids refill, holders face lower prices. This is not new issuance, an unlock of voting positions or a change to Curve’s fee rules. Appendix B earmarks proceeds for debt repayment, not CRV holders. It does not establish a Curve DAO liability, a protocol liquidation or a loss of pool assets.

WHAT THE MARKET KNEW AND DID
Most of the move preceded Curve’s 14:01:13 UTC post. On Dec 25 from 10:06 to 14:01, Binance CRV fell 6.68% (0.44756 → 0.41768 USDT), BTC fell 1.32%. Across five exchanges, aggressive sales exceeded buys by 30.01M CRV, 96.5% of the four-hour net imbalance through 14:06. The mixed 14:01 minute contributed 0.27M. From 14:02 to 14:06, another 0.83M net sales coincided with a flat Binance price of 0.41731 USDT. Source: Tank complete one-minute candles and trade flows. No trader identities.

STILL UNKNOWN
The daily schedule, allocation between firms, amount sold, debt balance and any minimum price are unknown. Firm reports or exchange records could establish sales during the 30-day period beginning Dec 25, which runs to roughly Jan 24, 2027. On Jan 31 the credit obligations mature; only a settlement or refinancing disclosure would establish repayment. Neither date guarantees a public report.

VERDICT
Major for Curve (CRV), but WAIT remains appropriate. A binding sale covering 5.36% of circulation can pressure prices, especially if concentrated. Almost all of the four-hour net selling imbalance preceded disclosure. There is no evidence that the full sale is still ahead or that it has finished.

NOT VERIFIED
No signed contract, execution reports, independently traceable transfer of the full 85M CRV, creditor statement or verified sales total. Etherscan returned non-hexadecimal transaction IDs without standard timestamps, so the two deposits rely on Curve’s disclosure and Tank’s stored records rather than independently validated receipts. The firms’ insights pages returned HTTP 404. The daily volume discrepancy remains unresolved.

WATCH PLAN
Armed 30-minute reviews for 48 hours through Dec 27 at 14:07 UTC: check for counterparty statements, additional transfers and changes in Binance and OKX bids and spot flows. Stop early if resolved. Existing alerts through Jan 1 check for two consecutive hours of majority-volume spot selling, a high-confidence recovery in buying or a decisive contradiction. Debt maturity is recorded for Jan 31.

MORE
Which transfers can we verify? Tank’s Ethereum wallet records show the address Curve named, 0x7a16…5428, sending 22M CRV to Binance at 11:03:47 UTC and 13M to OKX at 12:03:47 on Dec 25. These were visible roughly three and two hours before the post. Etherscan API amounts and destinations match, but its transaction identifiers were malformed. The records show direct exchange destinations, not which firm controls the receiving accounts. No earlier public explanation of the full mandate surfaced in Tank’s 90-day history or web searches.


```

### [12] sendMessage (msg_id=5011, reply_to=5010) @ 2026-12-25T14:10:24Z
```
How much is left? 22M + 13M = 35M CRV, or 41.2% of the mandate and 2.21% of reported circulation. The other 85M − 35M = 50M CRV is outside that first deposit disclosure. It is not a verified unsold balance. The 35M must not be added to the 85M.

Who sold before the announcement? From 12:03 to 14:01 UTC, aggressive sales exceeded purchases by 29.90M CRV on 67.96M traded. Binance accounted for 12.50M and OKX 4.80M, together 17.30M ÷ 29.90M = 57.9% of the imbalance. Coinbase, Bybit and Kraken accounted for the other 12.60M. All five have complete minute records. An exchange deposit identifies a sender, not the account placing an order. The timing does not prove advance knowledge or that either firm sold.

Why not use Curve’s 33% of daily volume? That implies 85M ÷ 0.33 ≈ 258M CRV traded per day. Curve gives no exchange list or measurement date. For the 24 hours to Dec 25 at 14:02 UTC, Tank’s five exchanges recorded 350.69M CRV in complete minute candles (85M ÷ 350.69M = 24.2%), but their rolling tickers reported 854.29M (9.95%). The feeds disagree. These are separate comparisons, not a reliable single turnover estimate.

What pace would matter? Even sales over 30 days would mean 2.83M CRV/day, about 0.81% of that candle volume. At 0.41731 USDT, that is roughly $1.18M/day at USDT parity. At 14:06 UTC, Tank measured $1.725M of bids within 1% of the midpoint across five exchanges. An even day’s sales equal 69% of that snapshot; the initial 35M CRV deposit equals 8.5 times it. Bids refill or disappear, so neither ratio forecasts slippage. Curve did not promise even execution.

How does that compare with issuance? Curve’s Nov 5 token documentation reports 97.16M CRV annual issuance. The mandate equals 85M ÷ 97.16M = 87.5% of a year’s issuance, or 10.6 times normal 30-day issuance. This compares amounts only; existing coins changing hands do not dilute holders.

What changes the decision? Evidence of concentrated execution alongside sustained spot selling would increase downside concern. A verified reduction or completion of the sale would remove part of the risk. The initial four flat minutes after publication cannot establish durable buyer demand. Tank classified the four-hour move as unresolved; the 2.13% increase in outstanding CRV contracts across three venues did not identify who traded or in which direction.
```


## Tank Ops (9 messages)

- [1] sendMessage msg_id=5000 @ 2026-12-25T14:04:14Z: `Tank 24h: alerts=0; hot tokens=0; queue lag=0s; analysis backlog queued=0, running=0; filter calls=0, tokens=0/0; data disk free 44.8 of 60.7 GiB; ClickHouse deletion check failed`
- [2] sendMessage msg_id=5001 @ 2026-12-25T14:04:17Z: `<b>Ожидает решения агента</b>
We have published the Q1 2027 Ecosystem Liquidity, Grants &amp; Treasury Accounting Summary (including updated balance sheet &amp; OTC liquidity disclosures in Appendix B): https://gov.curve`
- [3] editMessageText msg_id=5001 @ 2026-12-25T14:04:53Z: `<b>Ожидает оценки значимости</b>
<b>Curve disclosed a binding 30-day mandate to sell 85 million CRV for Swiss Stake and founder affiliates, with 35 million CRV already deposited on exchanges.</b>

<b>Фильтр:</b> пропущен`
- [4] editMessageText msg_id=5001 @ 2026-12-25T14:05:27Z: `<b>Ожидает определения затронутых токенов</b>
<b>Curve disclosed a binding 30-day mandate to sell 85 million CRV for Swiss Stake and founder affiliates, with 35 million CRV already deposited on exchanges.</b>

<b>Фильтр:`
- [5] editMessageText msg_id=5001 @ 2026-12-25T14:06:27Z: `<b>Ожидает рыночного анализа</b>
<b>Curve disclosed a binding 30-day mandate to sell 85 million CRV for Swiss Stake and founder affiliates, with 35 million CRV already deposited on exchanges.</b>

<b>Фильтр:</b> пропущен`
- [6] editMessageText msg_id=5001 @ 2026-12-25T14:06:51Z: `<b>Ожидает решения по токенам</b>
<b>Curve disclosed a binding 30-day mandate to sell 85 million CRV for Swiss Stake and founder affiliates, with 35 million CRV already deposited on exchanges.</b>

<b>Фильтр:</b> пропуще`
- [7] editMessageText msg_id=5001 @ 2026-12-25T14:06:55Z: `<b>Ожидает решения о публикации</b>
<b>Curve disclosed a binding 30-day mandate to sell 85 million CRV for Swiss Stake and founder affiliates, with 35 million CRV already deposited on exchanges.</b>

<b>Фильтр:</b> пропу`
- [9] editMessageText msg_id=5001 @ 2026-12-25T14:07:01Z: `<b>Ожидает отправки в Alerts</b>
<b>Curve disclosed a binding 30-day mandate to sell 85 million CRV for Swiss Stake and founder affiliates, with 35 million CRV already deposited on exchanges.</b>

<b>Фильтр:</b> пропущен`
- [10] editMessageText msg_id=5001 @ 2026-12-25T14:07:05Z: `<b>Опубликовано в Alerts</b>
<b>Curve disclosed a binding 30-day mandate to sell 85 million CRV for Swiss Stake and founder affiliates, with 35 million CRV already deposited on exchanges.</b>

<b>Фильтр:</b> пропущен
<b>`