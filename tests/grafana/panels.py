import json
import sys
import urllib.error
import urllib.request
from base64 import b64encode
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
EXPECTED = Path(__file__).with_name("panels.json")
START, END = "1767225600000", "1767226500000"


class Grafana:
    def __init__(self, address, password):
        self.base = f"http://{address}"
        self.token = b64encode(f"admin:{password}".encode()).decode()

    def query(self, target):
        body = {"from": START, "to": END, "queries": [{**target, "intervalMs": 600000, "maxDataPoints": 100}]}
        request = urllib.request.Request(
            self.base + "/api/ds/query",
            json.dumps(body).encode(),
            {"Content-Type": "application/json", "Authorization": f"Basic {self.token}"},
        )
        try:
            with urllib.request.urlopen(request, timeout=20) as response:
                answer = json.load(response)
        except urllib.error.HTTPError as error:
            answer = json.load(error)
        return answer["results"][target["refId"]]

    def table(self, sql):
        source = {"type": "grafana-postgresql-datasource", "uid": "tank-postgres"}
        return self.query({"refId": "A", "datasource": source, "format": "table", "rawSql": sql})


def columns(result):
    if result.get("error"):
        raise SystemExit(result["error"])
    answer = {}
    for frame in result["frames"]:
        values = frame.get("data", {}).get("values") or []
        for field, column in zip(frame["schema"].get("fields", []), values, strict=False):
            name = " / ".join([field["name"], *(field.get("labels") or {}).values()])
            if name != "oldest_due_seconds":
                answer[name] = column
    return answer


def main():
    grafana = Grafana(sys.argv[1], sys.stdin.read().strip())
    who = "SELECT current_user, current_schema, current_setting('transaction_read_only')"
    assert list(columns(grafana.table(who)).values()) == [["tank_grafana_reader"], ["tank_metrics"], ["on"]]
    for sql in (
        "SELECT * FROM tank.items LIMIT 0",
        'SELECT * FROM grafana."user" LIMIT 0',
        "CREATE TABLE tank_metrics.x ()",
    ):
        assert grafana.table(sql).get("error"), sql
    seen = {}
    for file in sorted((ROOT / "deploy/grafana/dashboards").glob("*.json")):
        for panel in json.loads(file.read_text())["panels"]:
            for target in panel.get("targets", []):
                seen[f"{file.stem} {panel['id']} {panel['title']}"] = columns(grafana.query(target))
    if sys.argv[2:] == ["--write"]:
        EXPECTED.write_text(json.dumps(seen, indent=1, ensure_ascii=False) + "\n")
    wrong = {
        name: value for name, value in seen.items() if json.loads(EXPECTED.read_text()).get(name) != value
    }
    assert not wrong and len(seen) == len(json.loads(EXPECTED.read_text())), json.dumps(wrong, indent=1)
    print(f"{len(seen)} panels show the expected rows")


if __name__ == "__main__":
    main()
