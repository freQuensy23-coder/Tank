# Telegram Output Transcript

## Tank Alerts (3 messages)

### [6] sendRichMessage (msg_id=5005, reply_to=0) @ 2026-12-25T14:15:01Z
```

```

### [8] sendMessage (msg_id=5007, reply_to=5005) @ 2026-12-25T14:17:41Z
```
DEEP RESEARCH

WHAT HAPPENED, BOTH SIDES
On Dec 25 at 14:15 UTC, DefiLlama’s holder revenue and fee feeds both showed $1.42M over 24 hours, $7.9M over 7 days and $18.4M over 30 days. The methodology says “Burned coins (all chain fees).” Plasma’s documentation explicitly excludes priority fees from burns. I found no DefiLlama maintainer response explaining the mismatch or confirming a correction.

HOW BIG
PlasmaScan reports fewer than 12 XPL (under $1) burned over 30 days to Dec 25. Relative to the API figure: $1 ÷ $18.4M × 100 = 0.00000544% at most. Against the Dec 25 scheduled unlock, 12 ÷ 227.8M × 100 = 0.00000527% at most. The burn barely offsets the amount becoming transferable. Unlocking is not minting or evidence of selling.

HOW IT REACHES THE TOKEN
Plasma burns only the base fee, currently 8 wei per unit of gas. Users can pay extra for priority. PlasmaScan shows 100% of those tips go to a Plasma wallet requiring 5 of 8 signatures. As of Dec 25 at 14:08 UTC, it recorded zero outgoing burns or holder distributions. Paying for transactions can require XPL, but a transfer to a spendable wallet neither destroys tokens nor entitles holders to income.

WHAT THE MARKET KNEW AND DID
Plasma disclosed the fee split Nov 10. On Dec 25, Binance XPL/USDT rose from 0.05360 at 13:45 UTC to 0.05959 by 14:02 (+11.2%), before the 14:03 bug report, and 0.06205 by 14:09 (+15.8% from 13:45), before CoinDesk at 14:10:26. By 14:14 it was 0.06311 (+17.7%). The dashboard’s first appearance is unknown, so trading ahead of the article doesn’t establish advance knowledge or causation. Source: Tank’s completed Binance minute bars; flows below.

STILL UNKNOWN
No published deadline for a correction. A maintainer response and a change to the API would clarify whether DefiLlama will revise historical data. Campaign terms, rebate amounts and post-incentive fee data are needed to measure sustainable demand. Unlock execution and subsequent sales require attributable wallet transfers and trade evidence; the schedule alone cannot establish either.

VERDICT
Since the alert, I verified the $18.4M figure directly with DefiLlama. It measures reported fees, not income for Plasma (XPL) holders. The 72% yield claim has no support. The discrepancy matters for valuation, but no change in holders’ rights or material supply reduction was found.

NOT VERIFIED
No independent block-by-block total, current circulating supply or market cap, actual Dec 25 unlock transfers or sales, or trader identities. Issue 4812 attributes the surge to temporary USDT0 incentives and mentions a pending fix; neither the campaign attribution nor an accepted fix was confirmed.

WATCH PLAN
Armed 30-minute checks through Dec 26 at 14:16 UTC for an API correction, a maintainer explanation, material burns or wallet payouts, and the XPL response. I’ll stop once resolved and report only changes that affect the investment case.

MORE
Does the 72% calculation work? CoinDesk cites $255M in market value. Using twelve 30-day periods gives $18.4M × 12 = $220.8M, or 86.6% of $255M. Exactly 72% would require $306.7M. Plasma’s $255M figure is from Nov 10, not a verified Dec 25 market cap. Either denominator uses the wrong numerator. Even repeating the explorer’s under-$1 burn twelve times gives under $12, not $220.8M. Neither calculation forecasts a cash payout.

Did reported activity accelerate? The fees API shows $7.9M in the last week, 43% of $18.4M. That’s $1.13M/day versus ($18.4M − $7.9M) ÷ 23 = $457K/day in the preceding 23 days, or 2.47×. Revenue repeats the same totals. Don’t add the three series. There’s no independent reconciliation of the gross amount to wallet receipts, or evidence that users would keep paying at this rate without incentives.


```

### [9] sendMessage (msg_id=5008, reply_to=5007) @ 2026-12-25T14:17:41Z
```
How large is the supply overhang? Plasma schedules 88.9M ecosystem + 138.9M team/investor XPL monthly through Sep 2028. At 0.06311 USDT per XPL, Dec 25’s scheduled amount is about 14.38M USDT. It equals 227.8M ÷ 1,597.2M = 14.3% of trailing 24-hour spot turnover across the five venues at 14:12 UTC (Tank exchange tickers). Turnover counts repeat trades; it doesn’t measure how much can be sold without moving the price.

Who traded and when? Tank’s complete one-minute exchange bars, Dec 25 UTC. Dollar figures are buyer-initiated minus seller-initiated trades, not capital inflows. Spot: Binance, Coinbase, OKX, Bybit, Kraken. Perpetual futures: Binance, OKX, Bybit, Hyperliquid. Same venues throughout.

• 13:03–14:02: Binance XPL +8.32% versus BTC +0.40%. Spot $1.253M − $879K = +$374K; futures +$488K. Binance accounted for +$157K of spot and Coinbase +$82K. Exchange data doesn’t identify the traders.
• 14:03–14:09: XPL +3.53%; spot +$156K, futures +$205K.
• 14:11–14:14: XPL +0.56%; spot +$26K, futures +$35K. The 14:10 publication minute is excluded to avoid mixing trades before and after the article. Returns use each window’s opening and closing prices.

What would change the conclusion? A data correction would change the displayed yield, not the fee split. A material increase in verified base-fee burns or a documented and executed distribution from the wallet would change the economics.
```


## Tank Ops (6 messages)

- [1] sendMessage msg_id=5000 @ 2026-12-25T14:13:25Z: `Tank 24h: alerts=0; hot tokens=0; queue lag=0s; analysis backlog queued=0, running=0; filter calls=0, tokens=0/0; data disk free 45.3 of 60.7 GiB; ClickHouse deletion check failed`
- [2] sendMessage msg_id=5001 @ 2026-12-25T14:13:29Z: `<b>Ожидает решения агента</b>
<b>Plasma (XPL) Jumps 18% as DefiLlama Shows $18.4M Monthly Burned Holders Revenue — Implying 72% Annualized Yield</b>
DefiLlama&#x27;s Holders Revenue dashboard spiked to $18.4M over 30 day`
- [3] editMessageText msg_id=5001 @ 2026-12-25T14:14:20Z: `<b>Ожидает оценки значимости</b>
<b>CoinDesk reports $18.4M in Plasma holder revenue over 30 days, but PlasmaScan shows less than $1 burned and no payouts from the fee wallet.</b>

<b>Фильтр:</b> пройден · релевантность `
- [4] editMessageText msg_id=5001 @ 2026-12-25T14:14:47Z: `<b>Ниже порога Alerts</b>
<b>CoinDesk reports $18.4M in Plasma holder revenue over 30 days, but PlasmaScan shows less than $1 burned and no payouts from the fee wallet.</b>

<b>Фильтр:</b> пройден · релевантность 96%, по`
- [5] editMessageText msg_id=5001 @ 2026-12-25T14:15:01Z: `<b>Ожидает отправки в Alerts</b>
<b>CoinDesk reports $18.4M in Plasma holder revenue over 30 days, but PlasmaScan shows less than $1 burned and no payouts from the fee wallet.</b>

<b>Фильтр:</b> пройден · релевантность `
- [7] editMessageText msg_id=5001 @ 2026-12-25T14:15:05Z: `<b>Опубликовано в Alerts</b>
<b>CoinDesk reports $18.4M in Plasma holder revenue over 30 days, but PlasmaScan shows less than $1 burned and no payouts from the fee wallet.</b>

<b>Фильтр:</b> пройден · релевантность 96%,`