"""A large ClickHouse page is decoded in a worker thread, so the event loop keeps running."""

import threading

import pytest

from tank import clickhouse_market as chm


@pytest.mark.parametrize("count,on_the_loop", [(1000, True), (1001, False)])
async def test_large_pages_decode_off_the_event_loop_in_order(monkeypatch, count, on_the_loop):
    record, threads = chm._record, set()

    def observed(collection, row):
        threads.add(threading.get_ident())
        return record(collection, row)

    monkeypatch.setattr(chm, "_record", observed)
    rows = [{"storage_key": str(n), "instrument_id": f"test:{n}", "complete": True} for n in range(count)]
    records = await chm._decode("mkt.flow_bars_1m", rows)
    assert [row["instrument_id"] for row in records] == [f"test:{n}" for n in range(count)]
    assert (threads == {threading.get_ident()}) is on_the_loop
