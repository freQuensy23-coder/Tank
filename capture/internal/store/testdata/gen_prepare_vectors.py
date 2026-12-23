"""Expected rows of prepare_vectors.json from tank.market_storage._prepare_records. The inputs
are the cases already in the file.

uv run python capture/internal/store/testdata/gen_prepare_vectors.py
"""

import json
from pathlib import Path

from tank.market_schema import MARKET_COLUMNS
from tank.market_storage import _prepare_records
from tank.util import jsonable

VECTORS = Path(__file__).resolve().parent / "prepare_vectors.json"


def main():
    cases = json.loads(VECTORS.read_text())
    for case in cases:
        columns = MARKET_COLUMNS[case["collection"]]
        unique = _prepare_records(case["collection"], case["records"], case["keys"], columns, False)
        case["expected"] = [[key, jsonable(record)] for key, record in unique.items()]
    VECTORS.write_text(json.dumps(cases, indent=1, sort_keys=True) + "\n")


if __name__ == "__main__":
    main()
