# Telegram Output Transcript

## Tank Alerts (4 messages)

### [5] sendRichMessage (msg_id=5004, reply_to=0) @ 2026-12-25T14:24:39Z
```

```

### [8] sendMessage (msg_id=5007, reply_to=5004) @ 2026-12-25T14:27:29Z
```
DEEP RESEARCH

WHAT HAPPENED, BOTH SIDES
A lookalike page stamped 14:13 UTC on December 25 claimed validators had stopped and demanded wallet approval within six hours. At 13:23 UTC, before that timestamp, Hyper Foundation reported 24 of 24 validators active, 0.19-second median blocks and stated: “Hyper Foundation will NEVER ask users to migrate HYPE tokens via a web portal.” Its homepage still reported normal blocks when checked at 14:23 UTC. The standing policy contradicts the request; it is not a response to this particular page.

HOW BIG
On Coinbase, 141,916 HYPE traded from 14:13 to 14:20 UTC on December 25. Dividing by 6,118,208 HYPE in the preceding 24 hours gives 2.32% of a day’s volume in seven minutes, or 4.77 times the prior average pace. The seven minutes before 14:13 already saw 145,475 HYPE. Source: Tank’s Coinbase HYPE/USD candles. No victim addresses or attributable transfers were verified, so losses as a share of supply cannot be calculated.

HOW IT REACHES THE TOKEN
The lookalike page asks for setApprovalForAll. A standard operator approval lets someone else transfer assets covered by a particular contract. It is not a HYPE migration, and the label alone doesn’t show which assets a real signature would expose. No verified change to HYPE balances, supply, staking or fee-funded purchases. Holders who never interact can still face price losses. Do not connect or sign. If you already signed, check transactions and revoke unfamiliar permissions through a trusted wallet interface; disconnecting alone does not revoke them.

WHAT THE MARKET KNEW AND DID
December 25 UTC, Coinbase HYPE/USD minute closes: $24.80 at 14:06 → $24.048 at 14:13 (−3.03%) → $23.295 at 14:20 (−3.13% more), before CoinDesk at 14:20:39. At 14:26 it was $22.973. So ($24.80−$23.295)/($24.80−$22.973) = 82% of that dollar drop preceded the article. Selling also preceded the page’s displayed time. No evidence identifies the traders or shows they knew of the notice. Source: Tank exchange bars; times are ends of completed minutes.

STILL UNKNOWN
An incident-specific statement and independent block timestamps could settle whether there was a brief disruption. Verified wallet receipts and transfers are needed to identify losses. No official response time is scheduled. The portal’s six-hour demand is not a protocol deadline.

VERDICT
Treat the Hyperliquid (HYPE) portal as phishing. The Foundation explicitly rules out web migrations. There is a real wallet risk, but the evidence does not establish a validator outage or a change to HYPE. The selloff was already underway before the page’s displayed time.

NOT VERIFIED
No independent block-by-block history, verified first social post, incident-specific denial, signed transaction payload, operator address, confirmed victim transfers or identified traders. The page’s own domain-registration notes are not independent ownership evidence. Market figures are calculations from Tank’s stored exchange data, not a trading signal.

WATCH PLAN
Armed 30-minute checks through 21:26 UTC on December 25 for official clarification, independent block history, trading interruptions and verified victim transfers. First check at 14:56 UTC. Stop early if resolved; report only findings that change the assessment.

MORE
Who issued it? The operator is unknown. Both the domain and reported handle substitute a zero for the “o” in “foundation.” The official status page lists hyperfoundation.org and app.hyperliquid.xyz. Hyper Foundation and Hyperliquid showed no matching announcement in the snapshots checked. CoinDesk said it could not reach the Foundation. The portal timestamp is self-reported, not independent proof of when the message spread.


```

### [9] sendMessage (msg_id=5008, reply_to=5007) @ 2026-12-25T14:27:29Z
```
Did trading stop? Tank recorded Hyperliquid HYPE perpetual trading in all 13 one-minute intervals from 14:13 to 14:26 UTC, totaling 167,101 + 24,649 + 58,486 = 250,236 HYPE. This weighs against a sustained halt, but trade records cannot establish continuous block production or withdrawal availability.

Who was selling? Tank’s complete one-minute trade records show which side initiated trades, not account identities. Below, negative values mean sellers initiated more trades by quantity than buyers. Numbers are thousands of HYPE, rounded, December 25 UTC. Spot: Binance, Coinbase, OKX, Bybit, Kraken. Perpetuals: Binance, OKX, Bybit, Hyperliquid.

| Interval | Spot buys minus sells | Perpetual buys minus sells |
|---|---:|---:|
| 14:06–14:13 | −359 | −359 |
| 14:13–14:20 | −366 | −375 |
| 14:21–14:26 | −124 | −129 |

The 14:20 minute straddles publication and is excluded from that comparison. For example, 14:13–14:20 spot: 143,641 bought − 509,274 sold = −365,633 HYPE. This is trading pressure, not money stolen or withdrawn.

Did outstanding contracts grow? No. Across those four perpetual venues, open interest fell from 34.093 million HYPE at 14:05 to 29.585 million at 14:24:56 UTC: 29.585/34.093 − 1 = −13.2% (Tank venue readings). That does not distinguish voluntary exits from liquidations.

Was Bitcoin falling too? Binance BTC/USDT rose from 74,530.67 to 74,623.91 USDT between 14:06 and 14:26 (+0.13%), while Coinbase HYPE/USD lost 7.37%. That contrast does not establish what caused the HYPE decline. CoinDesk’s reported 7.8% fall to $22.86 lacks an exchange and start time for exact replication.
```

### [11] sendRichMessage (msg_id=5010, reply_to=5004) @ 2026-12-25T14:28:32Z
```

```


## Tank Ops (10 messages)

- [1] sendMessage msg_id=5000 @ 2026-12-25T14:23:39Z: `Tank 24h: alerts=0; hot tokens=0; queue lag=0s; analysis backlog queued=0, running=0; filter calls=0, tokens=0/0; data disk free 45.1 of 60.7 GiB; ClickHouse deletion check failed`
- [2] sendMessage msg_id=5001 @ 2026-12-25T14:23:43Z: `<b>Ожидает решения агента</b>
<b>HYPE Drops Nearly 8% Amid Unconfirmed Reports of Emergency Validator Halt and Migration Portal</b>
HYPE fell 7.8% after a viral notice hosted at hyperfoundati0n.org and shared by @HyperFo`
- [3] editMessageText msg_id=5001 @ 2026-12-25T14:24:08Z: `<b>Ожидает оценки значимости</b>
<b>CoinDesk reports a six-hour HYPE migration demand from a lookalike domain; Hyper Foundation reports normal block production.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
`
- [4] editMessageText msg_id=5001 @ 2026-12-25T14:24:29Z: `<b>Ниже порога Alerts</b>
<b>CoinDesk reports a six-hour HYPE migration demand from a lookalike domain; Hyper Foundation reports normal block production.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Аген`
- [6] editMessageText msg_id=5001 @ 2026-12-25T14:24:39Z: `<b>Ожидает отправки в Alerts</b>
<b>CoinDesk reports a six-hour HYPE migration demand from a lookalike domain; Hyper Foundation reports normal block production.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
`
- [7] editMessageText msg_id=5001 @ 2026-12-25T14:24:43Z: `<b>Опубликовано в Alerts</b>
<b>CoinDesk reports a six-hour HYPE migration demand from a lookalike domain; Hyper Foundation reports normal block production.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>А`
- [10] sendMessage msg_id=5009 @ 2026-12-25T14:27:47Z: `<b>Ниже порога Alerts</b>
<b>CoinDesk reports a six-hour HYPE migration demand from a lookalike domain; Hyper Foundation reports normal block production.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>Аген`
- [12] editMessageText msg_id=5001 @ 2026-12-25T14:28:32Z: `<b>Ожидает отправки в Alerts</b>
<b>CoinDesk reports a six-hour HYPE migration demand from a lookalike domain; Hyper Foundation reports normal block production.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
`
- [13] editMessageText msg_id=5009 @ 2026-12-25T14:28:36Z: `<b>Опубликовано в Alerts</b>
<b>CoinDesk reports a six-hour HYPE migration demand from a lookalike domain; Hyper Foundation reports normal block production.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>А`
- [14] editMessageText msg_id=5001 @ 2026-12-25T14:28:40Z: `<b>Опубликовано в Alerts</b>
<b>CoinDesk reports a six-hour HYPE migration demand from a lookalike domain; Hyper Foundation reports normal block production.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50%
<b>А`