import itertools
from datetime import UTC, datetime, timedelta

from tank import util

STARTED = datetime(2026, 12, 24, tzinfo=UTC)
READINGS = itertools.count()
util.utcnow = lambda: STARTED + timedelta(milliseconds=next(READINGS))
