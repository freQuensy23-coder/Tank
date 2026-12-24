"""Shared primitives of the market reads: venue keys, declared precision and exact decimal context."""

from decimal import localcontext
from functools import wraps
from inspect import iscoroutinefunction

from tank.time_precision import propagate_timestamp
from tank.util import iso


def timestamp_fields(field, value, precision):
    """Emit caller-declared source precision through the shared time contract."""
    return propagate_timestamp(
        {field: iso(value) if value is not None else None, field + "_prec": precision},
        field,
    ).fields(field)


def precise(function):
    """Preserve full EVM-scale quantities/products without the default28digit rounding."""
    if iscoroutinefunction(function):

        @wraps(function)
        async def asynchronous(*args, **kwargs):
            with localcontext() as ctx:
                ctx.prec = 100
                return await function(*args, **kwargs)

        return asynchronous

    @wraps(function)
    def synchronous(*args, **kwargs):
        with localcontext() as ctx:
            ctx.prec = 100
            return function(*args, **kwargs)

    return synchronous


class SemanticError(ValueError):
    pass


def venue_key(instrument):
    venue = instrument["venue"].lower()
    perp = instrument.get("market_type", "SPOT").lower() not in ("spot",)
    if venue.startswith("binance"):
        return "binance.usdm" if perp or venue.endswith("usdm") else "binance.spot"
    if venue.startswith("bybit"):
        return "bybit.linear" if perp else "bybit.spot"
    if venue.startswith("okx"):
        return "okx.swap" if perp else "okx.spot"
    if venue.startswith("hyperliquid"):
        return "hyperliquid.perp"
    return venue.split(".")[0] + ".spot"
