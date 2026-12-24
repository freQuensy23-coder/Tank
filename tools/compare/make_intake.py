import argparse
import base64
import gzip
import json
import sys
from pathlib import Path

MOMENT = "2026-12-24T00:00:00.000000Z"
BINANCE = "https://www.binance.com/bapi/composite/v1/public/cms/article/detail/query?articleCode="
EVENTS = [
    ("ondo", "ondo:ONDO", "Ondo launches tokenized exposure to private companies", "LIVE"),
    ("uniswap", "uniswap:UNI", "Uniswap launches a new hook on Ethereum mainnet", "LIVE"),
    ("aave", "aave:AAVE", "Aave governance discusses a deployment on a new network", "PROPOSED"),
    ("hyperliquid", "hyperliquid:HYPE", "Hyperliquid lists a new perpetual market", "APPROVED"),
    ("chainlink", "chainlink:LINK", "Chainlink adds a data feed for tokenized stocks", "LIVE"),
    ("ethereum", "ethereum:ETH", "Ethereum client teams ship a release", "SIGNED"),
]


def second_links(feed, payload, source_id):
    from tank.sources import parsers

    kind = str(feed.get("kind", feed.get("format", "rss"))).lower()
    if source_id == "S09":
        rows = parsers.json_items(payload, source_id)
        return [BINANCE + str(row["external_id"]) for row in rows]
    if source_id == "S01":
        return [row["url"] for row in parsers.feeds(payload, source_id, feed)]
    if feed.get("article_pattern") or "article" in kind or "html" in kind:
        return [row["url"] for row in parsers.article_links(payload, feed)]
    return []


def pages_of(sources, bodies):
    def body(name):
        return (bodies / name).read_bytes()

    feeds, pages = [], []
    for source in sources:
        for index, feed in enumerate(source.get("feeds", [])):
            name = f"{source['source_id']}_{index}.gz"
            if not (bodies / name).exists():
                continue
            feeds.append({"source_id": source["source_id"], "index": index})
            pages.append((feed["url"], body(name), 1))
            links = second_links(feed, gzip.decompress(body(name)), source["source_id"])
            last = None
            for number, url in enumerate(links):
                saved = bodies / f"article_{source['source_id']}_{index}_{number}.gz"
                known = saved.exists()
                if known or last:
                    pages.append((url, body(saved.name), 1) if known else (url, last, 2))
                last = body(saved.name) if known else None
    return feeds, pages


def main():
    parser = argparse.ArgumentParser(description="Make the comparison case of the recorded source bodies.")
    parser.add_argument("bodies", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--reference", type=Path, required=True)
    options = parser.parse_args()
    sys.path.insert(0, str(options.reference.resolve() / "src"))
    import yaml

    config = yaml.safe_load((options.reference / "config/sources.yaml").read_text())
    registry = yaml.safe_load((options.reference / "config/registry.yaml").read_text())
    tokens = {row["token_id"] for row in registry["tokens"]}
    feeds, pages = pages_of(config["sources"], options.bodies)
    events = [
        {"entity_id": entity, "token_id": token, "statement": statement, "stage": stage}
        for entity, token, statement, stage in EVENTS
        if token in tokens
    ]
    case = {
        "version": 1,
        "at": MOMENT,
        "feeds": feeds,
        "pages": [
            {"url": url, "round": number, "gzip": base64.b64encode(body).decode()}
            for url, body, number in pages
        ],
        "events": events,
    }
    options.output.write_text(json.dumps(case))
    print(len(feeds), "feeds", len(pages), "pages", len(events), "events")


if __name__ == "__main__":
    main()
