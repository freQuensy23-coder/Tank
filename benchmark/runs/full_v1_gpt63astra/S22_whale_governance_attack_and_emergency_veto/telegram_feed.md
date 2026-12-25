# Telegram Output Transcript

## Tank Alerts (3 messages)

### [5] sendRichMessage (msg_id=5004, reply_to=0) @ 2026-12-25T16:35:29Z
```

```

### [8] sendMessage (msg_id=5007, reply_to=5004) @ 2026-12-25T16:38:58Z
```
DEEP RESEARCH

WHAT HAPPENED, BOTH SIDES
On Dec 25, The Block reported that a wallet voted 18M ZRX for proposal #16, above the 10M threshold. The title advertised a 0.5% fee. At 16:32 UTC a community warning said the only instruction would send the treasury to the proposer. I found no authenticated statement from the proposer. Neither @0xProject nor @zeroexprotocol showed an announcement in the prior 24 hours as of 16:37 UTC. Neither side independently confirms the account. Quorum is not final passage or payment.

HOW BIG
If the forum amount is correct, 6,062,555 ZRX is the entire previously documented treasury. Dividing by 848.4M circulating ZRX (Nov 10 CoinGecko snapshot) gives 0.715%. At Binance’s Dec 25 16:36 UTC close of 0.102923 USDT, that is about $624k, not the forum’s $536k, assuming USDT near $1. The same supply estimate implies an $87.3M market cap. Against Tank’s five-venue spot volume of 279.82M ZRX over 24 hours to 16:35:47 UTC, the amount is 2.17%. Neither comparison measures actual sales.

HOW IT REACHES THE TOKEN
0x helps apps find and execute token swaps. ZRX voters can direct treasury spending. The June 28 governance note says that treasury does not control the swap contract registry, API or Matcha fees. The reported instruction moves existing ZRX to one wallet. It would leave less for community spending without changing total supply, requiring a sale or paying holders. No evidence supports applying 0.5% to swap volume, let alone distributing it. DefiLlama lacks a supported holder-revenue series here; that is not a measured zero.

WHAT THE MARKET KNEW AND DID
Most of the rally preceded The Block at 16:31:05 UTC on Dec 25. Tank’s Binance minute closes, 15:31–16:31: ZRX rose from 0.088866 to 0.101876 USDT (+14.64%); BTC fell 0.13%. From 16:32 to 16:36 ZRX added 0.51% to 0.102923 USDT. Across five spot venues, aggressive buys minus sells were +3.97M ZRX in the first hour and +171k ZRX in those four later minutes. The report minute is separate below. The treasury’s limited powers were public before the vote. No trader identities or reliable proposal creation time establish who knew what first.

STILL UNKNOWN
The reported three-day vote points to around Dec 28, not a confirmed deadline. A valid Ethereum creation record would settle the instructions and voting window. Vote records and final contract status would establish whether it passes. A successful execution plus a matching ZRX transfer from the treasury would confirm a loss of control. A rejection would resolve this proposal without that payment. An exchange deposit alone would not prove a sale.

VERDICT
Material treasury risk, not evidence of new income for 0x (ZRX) holders. The reported transfer could remove the entire governance treasury. Neither that transfer nor the advertised fee change is confirmed. Most of the rally happened before the article.

NOT VERIFIED
The explorer URL has 65 hexadecimal characters after 0x instead of 64. I could not authenticate the proposal, vote logs, exact deadline, current balances, wallet owner or any execution. The forum warning is not an official denial. No reliable current circulating-supply reading or wallet-to-exchange trail was available.

WATCH PLAN
Armed checks every 30 minutes through Dec 29 at 16:36 UTC, stopping sooner if resolved. Tank will look for a statement from 0x or the proposer, verifiable instructions and votes, a final result, execution and any onward transfers to exchanges. Only decision-relevant changes warrant a follow-up.

MORE
Does the title match what voters would authorize? The forum warning says no. The published transaction description names the ZRX token itself as the target and lists only transfer(address,uint256). Its amount divided by 10¹⁸ is 6,062,555 ZRX. It names 0x1743…7440 as both proposer and recipient. The Block names that same wallet as the voter. The hash problem means this is an interpretation of the published text, not an independently verified Ethereum transaction.


```

### [9] sendMessage (msg_id=5008, reply_to=5007) @ 2026-12-25T16:38:58Z
```
Can one wallet decide the result? The reported 18M ZRX vote ÷ 10M ZRX quorum = 1.8× the participation threshold. A single vote of that size suffices for quorum, not necessarily victory. No authenticated opposing tally or final result was available. The Block’s reported 149M ZRX wallet balance is not the same as voting power.

Has anything moved? The Dec 25 Etherscan V2 balance checks returned zero for both wallets, but the transfer queries also returned empty histories for both. That conflicts with the Nov 10 on-chain snapshot of 6.06M treasury ZRX and 149.16M ZRX at the other address. An independent Blockscout check failed. Those results cannot establish either an empty treasury or an intact one.

Could a sale matter? At 16:35:56 UTC on Dec 25, Tank recorded spot bids within 1% of the midpoint of $630k on Binance, $330k on Coinbase, $240k on OKX, $180k on Bybit and $120k on Kraken. The hypothetical $624k transfer equals 42% of those $1.50M combined bids and 99% of Binance’s alone. Orders can change or disappear. This is a liquidity comparison, not a sale or a price-impact forecast.

When did traders act? Binance ZRX moved from 0.088663 USDT at the end of 16:04 to 0.094027 at the end of 16:15, well before the article. About 93% of the 15:31–16:36 absolute rise occurred by 16:31: (0.101876 − 0.088866) ÷ (0.102923 − 0.088866). That is before the report, not necessarily before the proposal became public.

Who traded? Tank’s complete one-minute trade summaries, Dec 25 UTC. Figures are aggressive purchases minus aggressive sales, in ZRX. Spot covers the five venues above. Perpetual futures cover Binance, Bybit and OKX.

| Window | Spot | Perpetuals |
|---|---:|---:|
| 15:31–16:31 | +3.973M | +3.816M |
| 16:31–16:32, includes article | +150k | +146k |
| 16:32–16:36 | +171k | +169k |

For example, pre-report spot was 11.068M bought minus 7.095M sold. Binance accounted for 1.671M ÷ 3.973M = 42% of the difference. Exchange data identify venues and the side initiating trades, not account owners. Nothing ties these purchases to the proposer.
```


## Tank Ops (11 messages)

- [2] sendMessage msg_id=5001 @ 2026-12-25T16:34:14Z: `Tank 24h: alerts=0; hot tokens=0; queue lag=0s; analysis backlog queued=0, running=1; filter calls=1, tokens=120/2; data disk free 44.9 of 60.7 GiB; ClickHouse deletion check failed`
- [3] editMessageText msg_id=5000 @ 2026-12-25T16:34:52Z: `<b>Ожидает оценки значимости</b>
<b>The Block reports quorum for 0x treasury proposal #16; a governance forum warning says it would transfer the entire ZRX balance to the proposer rather than enable fees.</b>

<b>Фильтр:`
- [4] editMessageText msg_id=5000 @ 2026-12-25T16:35:19Z: `<b>Ниже порога Alerts</b>
<b>The Block reports quorum for 0x treasury proposal #16; a governance forum warning says it would transfer the entire ZRX balance to the proposer rather than enable fees.</b>

<b>Фильтр:</b> пр`
- [6] editMessageText msg_id=5000 @ 2026-12-25T16:35:29Z: `<b>Ожидает отправки в Alerts</b>
<b>The Block reports quorum for 0x treasury proposal #16; a governance forum warning says it would transfer the entire ZRX balance to the proposer rather than enable fees.</b>

<b>Фильтр:`
- [7] editMessageText msg_id=5000 @ 2026-12-25T16:35:33Z: `<b>Опубликовано в Alerts</b>
<b>The Block reports quorum for 0x treasury proposal #16; a governance forum warning says it would transfer the entire ZRX balance to the proposer rather than enable fees.</b>

<b>Фильтр:</b>`
- [10] sendMessage msg_id=5009 @ 2026-12-25T16:39:10Z: `<b>Ниже порога Alerts</b>
<b>The Block reports quorum for 0x treasury proposal #16; a governance forum warning says it would transfer the entire ZRX balance to the proposer rather than enable fees.</b>

<b>Фильтр:</b> пр`
- [11] editMessageText msg_id=5000 @ 2026-12-25T16:40:21Z: `<b>Ниже порога Alerts</b>
<b>The Block reports quorum for 0x treasury proposal #16; a governance forum warning says it would transfer the entire ZRX balance to the proposer rather than enable fees.</b>

<b>Фильтр:</b> пр`
- [12] editMessageText msg_id=5009 @ 2026-12-25T16:40:25Z: `<b>Ниже порога Alerts</b>
<b>The Block reports quorum for 0x treasury proposal #16; a governance forum warning says it would transfer the entire ZRX balance to the proposer rather than enable fees.</b>

<b>Фильтр:</b> пр`
- [13] editMessageText msg_id=5000 @ 2026-12-25T16:40:32Z: `<b>Ожидает отправки в Alerts</b>
<b>The Block reports quorum for 0x treasury proposal #16; a governance forum warning says it would transfer the entire ZRX balance to the proposer rather than enable fees.</b>

<b>Фильтр:`
- [14] editMessageText msg_id=5009 @ 2026-12-25T16:40:36Z: `<b>Ожидает отправки в Alerts</b>
<b>The Block reports quorum for 0x treasury proposal #16; a governance forum warning says it would transfer the entire ZRX balance to the proposer rather than enable fees.</b>

<b>Фильтр:`