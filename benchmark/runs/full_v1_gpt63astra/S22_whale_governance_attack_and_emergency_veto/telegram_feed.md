# Telegram Output Transcript

## Tank Alerts (4 messages)

### [9] sendRichMessage (msg_id=5008, reply_to=0) @ 2026-12-25T14:15:47Z
```

```

### [11] sendMessage (msg_id=5010, reply_to=5008) @ 2026-12-25T14:18:50Z
```
DEEP RESEARCH

WHAT HAPPENED, BOTH SIDES
On Dec 25, The Block reported that proposal #16 cleared quorum under a title promising a 0.5% fee. A community warning on the 0x forum says the only instruction sends 6,062,555 ZRX to the proposer. I found no authenticated statement from the proposer or response from 0x Labs. The forum warning is not an official finding, and silence establishes neither endorsement nor denial.

HOW BIG
At Tank’s Dec 25 14:15 UTC reference price, 6,062,555 ZRX × $0.102581 = $621,903. Using the Nov 10 CoinGecko snapshot of 848.40M circulating ZRX, that is 0.715% of supply and the same share of an estimated $87.03M market cap. The forum’s $536,000 implies $0.0884 per ZRX. The amount matches 100% of the Nov 10 treasury snapshot, not a confirmed current balance.

HOW IT REACHES THE TOKEN
The 0x governance background says the treasury controls its own funds, not Settler, Swap API or Matcha fees. The v4 fee multiplier was zero. The reported transfer would move existing ZRX from voter control to one wallet. It would neither mint tokens nor require a sale. There is no verified basis for applying 0.5% to trading volume or forecasting holder income, buybacks or burns.

WHAT THE MARKET KNEW AND DID
The treasury’s limited powers were public by June 28. I found no earlier notice of #16 in Tank’s 90-day history or web searches. On Dec 25, Binance ZRX/USDT rose from 0.087806 at 13:30 to 0.101016 at 14:10 UTC, before The Block’s 14:10:25 story. That’s 13.21 cents per dollar invested (+15.05% using the starting price). By 14:15 it reached 0.102581 (+1.55% from 14:10). Five exchanges recorded net aggressive purchases of 3.95M ZRX before 14:10 and 326,242 ZRX afterward through 14:15. Trade records do not identify buyers.

STILL UNKNOWN
The forum reported three days remaining on Dec 25, suggesting a Dec 28 review, not a verified closing time. A valid proposal receipt and contract vote records would establish terms, deadline and tally. A final tally or cancellation would settle the vote. Only a successful execution receipt and matching token transfer would establish that funds moved.

VERDICT
Correction: I overstated verification in the first alert. The explorer link has an invalid transaction identifier. The reported transfer could cost voters control of the entire treasury, but it is not confirmed. There is no evidence that ZRX holders will receive the advertised fee.

NOT VERIFIED
No authenticated creation transaction, vote log, exact deadline, current treasury balance, execution, or exchange transfer. No verified current circulating supply or holder revenue series. The 14:08 explorer timestamp is not a reliable creation time. The reported 16% headline uses an unspecified starting point; the market figures here use explicit UTC boundaries.

WATCH PLAN
Armed 30-minute checks through Dec 29 at 14:16 UTC for an official statement, valid proposal and vote records, cancellation, execution and any exchange deposit. Stop once resolved. Tank also watches for an hourly close below $0.095801 and two consecutive hours of majority spot selling.

MORE
Correction to the first card: why change confidence?
The explorer link returned a readable description, but the identifier after 0x contains 65 hexadecimal characters. An Ethereum transaction hash has 32 bytes × 2 = 64. I treated that page as proof too soon. The mismatch could be a bad link; it does not disprove the proposal. I reduced certainty from HIGH to MEDIUM.

Does the treasury still have the funds?
The Nov 10 on-chain snapshot showed 6,062,555 ZRX. On Dec 25 around 14:17 UTC, Etherscan V2 returned zero for the treasury’s ZRX balance and no token transfers in its history. That history cannot reconcile the earlier balance. Neither a drain nor an intact balance is established. If the balance really is zero, the reported transfer cannot settle as written without more funds.

Did the intended recipient vote for itself?

```

### [12] sendMessage (msg_id=5011, reply_to=5010) @ 2026-12-25T14:18:50Z
```
The Block names 0x1743DFe7…7440 as voting in favor. The forum identifies the proposer as recipient with the same prefix; the questionable explorer page gives the full matching address. Reported vote: 18M ÷ 10M = 1.8 times quorum. Quorum is the minimum participation threshold, not the result. A wallet balance is not the same as voting power. The wallet’s operator and vote are unconfirmed.

How much of the move preceded the warning?
Tank one-minute trade records, Dec 25 UTC. Binance ZRX/USDT returns use the last price before each boundary. Flow is buyer-initiated minus seller-initiated ZRX across Binance, Coinbase, OKX, Bybit and Kraken, all 225 venue-minutes complete.

| UTC | Price change | Net ZRX |
|---|---:|---:|
| 13:30–14:00 | +9.11% | +2,432,099 |
| 14:00–14:08 | +4.35% | +1,221,600 |
| 14:08–14:10 | +1.04% | +296,187 |
| 14:10–14:11 | +0.52% | +147,976 |
| 14:11–14:15 | +1.03% | +178,266 |

The 14:10 minute includes 25 seconds before the story. The forum warning is timestamped 14:11 to the minute. About 93% of the net buying came before 14:10 (3.950M ÷ 4.276M). This establishes timing relative to press coverage, not prior knowledge or insider trading. The original card’s 14:00 start was an hourly bucket, not the proposal time.

Could a sale matter?
At 14:15 UTC Tank measured $1.50M in displayed bids within 1% across five exchanges. At the reference price, $621,903 ÷ $1.50M = 41.5% of those bids, versus $621,903 ÷ $67.2M = 0.93% of covered trailing 24-hour spot volume at 14:12. A fast sale could matter more than daily volume suggests. Orders can change or disappear. No sale or exchange deposit was verified.
```

### [13] sendMessage (msg_id=5012, reply_to=5008) @ 2026-12-25T14:18:56Z
```
Correction to the return calculation: Binance ZRX/USDT rose by 0.01321083 USDT per ZRX from 13:30 to 14:10 UTC on Dec 25. Dividing by the opening reference of 0.08780560 gives 15.05%, or 15.05 cents per dollar invested, not 13.21 cents. Source: Tank’s Binance spot minute closes. The percentage and timing conclusion stand.
```


## Tank Ops (13 messages)

- [4] editMessageText msg_id=5001 @ 2026-12-25T14:14:45Z: `<b>Ожидает определения затронутых токенов</b>
<b>0x treasury proposal #16 would send the full ZRX balance to its proposer, not activate fees. The Block reports quorum was reached.</b>

<b>Фильтр:</b> пройден · релевантно`
- [5] editMessageText msg_id=5001 @ 2026-12-25T14:15:10Z: `<b>Ожидает рыночного анализа</b>
<b>0x treasury proposal #16 would send the full ZRX balance to its proposer, not activate fees. The Block reports quorum was reached.</b>

<b>Фильтр:</b> пройден · релевантность 96%, поро`
- [6] editMessageText msg_id=5001 @ 2026-12-25T14:15:34Z: `<b>Ожидает решения по токенам</b>
<b>0x treasury proposal #16 would send the full ZRX balance to its proposer, not activate fees. The Block reports quorum was reached.</b>

<b>Фильтр:</b> пройден · релевантность 96%, пор`
- [7] editMessageText msg_id=5001 @ 2026-12-25T14:15:38Z: `<b>Ожидает решения о публикации</b>
<b>0x treasury proposal #16 would send the full ZRX balance to its proposer, not activate fees. The Block reports quorum was reached.</b>

<b>Фильтр:</b> пройден · релевантность 96%, п`
- [8] editMessageText msg_id=5001 @ 2026-12-25T14:15:47Z: `<b>Ожидает отправки в Alerts</b>
<b>0x treasury proposal #16 would send the full ZRX balance to its proposer, not activate fees. The Block reports quorum was reached.</b>

<b>Фильтр:</b> пройден · релевантность 96%, поро`
- [10] editMessageText msg_id=5001 @ 2026-12-25T14:15:51Z: `<b>Опубликовано в Alerts</b>
<b>0x treasury proposal #16 would send the full ZRX balance to its proposer, not activate fees. The Block reports quorum was reached.</b>

<b>Фильтр:</b> пройден · релевантность 96%, порог 50`
- [14] sendMessage msg_id=5013 @ 2026-12-25T14:19:12Z: `<b>Ожидает решения о публикации</b>
<b>0x treasury proposal #16 would send the full ZRX balance to its proposer, not activate fees. The Block reports quorum was reached.</b>

<b>Фильтр:</b> пройден · релевантность 96%, п`
- [15] editMessageText msg_id=5001 @ 2026-12-25T14:20:26Z: `<b>Ожидает решения о публикации</b>
<b>0x treasury proposal #16 would send the full ZRX balance to its proposer, not activate fees. The Block reports quorum was reached.</b>

<b>Фильтр:</b> пройден · релевантность 96%, п`
- [16] editMessageText msg_id=5001 @ 2026-12-25T14:21:18Z: `<b>Ожидает отправки в Alerts</b>
<b>0x treasury proposal #16 would send the full ZRX balance to its proposer, not activate fees. The Block reports quorum was reached.</b>

<b>Фильтр:</b> пройден · релевантность 96%, поро`
- [17] editMessageText msg_id=5013 @ 2026-12-25T14:21:22Z: `<b>Ожидает отправки в Alerts</b>
<b>0x treasury proposal #16 would send the full ZRX balance to its proposer, not activate fees. The Block reports quorum was reached.</b>

<b>Фильтр:</b> пройден · релевантность 96%, поро`