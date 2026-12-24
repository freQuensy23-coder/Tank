SELECT '== difference 1: flow_bars_1m.h, largest move up and down over an outcome horizon';
INSERT INTO mkt.flow_bars_1m (instrument_id, token_id, venue, minute_start, buy_qty, sell_qty, n_buy, n_sell, sum_sq_qty, h, l, c, complete, recorded_at, _version) VALUES
 ('diff','DIFF','okx','2026-12-01 10:00:00',1,1,1,1,2,110,99,100,true,'2026-12-01 10:01:01',1),
 ('diff','DIFF','okx','2026-12-01 10:01:00',1,1,1,1,2,103,90,101,true,'2026-12-01 10:02:01',1),
 ('diff','DIFF','okx','2026-12-01 10:02:00',0,0,0,0,0,NULL,NULL,NULL,true,'2026-12-01 10:03:01',1);
SELECT 'ok: entry 100, best +10%, worst -10%; from closes alone it would be +1% and 0%' WHERE NOT throwIf((SELECT (round(toFloat64(max(h))/100-1,6), round(toFloat64(min(l))/100-1,6), round(toFloat64(max(c))/100-1,6), round(toFloat64(min(c))/100-1,6)) FROM mkt.flow_bars_1m FINAL WHERE instrument_id='diff') != (0.1,-0.1,0.01,0), 'h');
