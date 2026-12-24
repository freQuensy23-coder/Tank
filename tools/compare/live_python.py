import argparse
import asyncio
import json
import os
import time as real
from datetime import timedelta
from pathlib import Path

import python_world
from run_python import write

ADDRESS = "http://127.0.0.1:18899/v1/responses"
NOTE = (
    "\n\nThe skills tank-event-analyst and tank-data follow in full. This session has no shell and no network. "
    "read_token_context gives a file of /workspace/token-context/ and read_sql reads PostgreSQL.\n\n"
)
GUIDE = "# Finding record IDs for tool arguments"
READ = {
    "name": "read_token_context",
    "description": "Read one Markdown file of /workspace/token-context/. An empty file means no research.",
    "input_schema": {
        "type": "object",
        "additionalProperties": False,
        "properties": {"token_id": {"type": "string"}},
        "required": ["token_id"],
    },
}
QUERY = {
    "name": "read_sql",
    "description": "Run one read-only PostgreSQL query. The answer is a JSON list of at most 200 rows.",
    "input_schema": {
        "type": "object",
        "additionalProperties": False,
        "properties": {"query": {"type": "string"}},
        "required": ["query"],
    },
}
MOST, ROWS = 80, 200


class Listener(python_world.Transport):
    def __init__(self, pages=()):
        super().__init__(pages)
        self.heard = []

    async def openma(self, method, path, **options):
        if method == "POST" and path.endswith("/events"):
            for event in options["json"]["events"]:
                self.heard += [
                    part["text"] for part in event.get("content", []) if part.get("type") == "text"
                ]
        return await super().openma(method, path, **options)


def instructions(reference):
    from tank.openma_sync import SYSTEM

    folder = reference / "config" / "skills"
    names = ("tank-event-analyst/SKILL.md", "tank-data/SKILL.md")
    guide = (folder / "tank-data/references/DATA_GUIDE.md").read_text()
    records = GUIDE + guide.partition("\n" + GUIDE)[2].partition("\n# ")[0]
    return SYSTEM + NOTE + "\n\n".join([*((folder / name).read_text() for name in names), records])


def tools(reference):
    listed = json.loads((reference / "config/skills/tank-event-analyst/tools.json").read_text())
    return [
        {
            "type": "function",
            "name": tool["name"],
            "description": tool["description"],
            "parameters": tool["input_schema"],
            "strict": False,
        }
        for tool in [*listed, READ, QUERY]
    ]


class Analyst:
    def __init__(self, world, reference, options, sheets):
        import httpx

        self.world, self.options, self.sheets = world, options, sheets
        self.instructions, self.tools = instructions(reference), tools(reference)
        self.input, self.calls, self.log = [], [], []
        key = os.environ["LOCAL_CODEX_API_KEY"]
        self.http = httpx.AsyncClient(headers={"Authorization": "Bearer " + key}, timeout=600)
        self.ticked = world.clock.now

    async def ask(self):
        body = {
            "model": self.options.model,
            "instructions": self.instructions,
            "tools": self.tools,
            "input": self.input,
            "reasoning": {"effort": "medium"},
            "include": ["reasoning.encrypted_content"],
            "store": False,
            "parallel_tool_calls": True,
        }
        for attempt in range(6):
            answer = await self.http.post(ADDRESS, json=body)
            if answer.status_code == 200 and answer.json().get("status") == "completed":
                return answer.json()["output"]
            print("model", answer.status_code, answer.text[:300], flush=True)
            await asyncio.sleep(10 * (attempt + 1))
        raise RuntimeError("The model does not answer")

    async def follow(self, passed):
        await self.world.reach(self.world.clock.now + timedelta(seconds=max(1, round(passed))))
        if self.world.clock.now - self.ticked >= timedelta(minutes=1):
            self.ticked = self.world.clock.now
            await self.world.tick()
            self.record("@tick", {})

    def record(self, tool, arguments, **more):
        entry = {"n": len(self.calls) + 1, "at": python_world.market_rows.shown(self.world.clock.now)}
        entry |= {"tool": tool, "arguments": arguments, "result": None, "status": "OK"}
        self.calls.append(entry | more)

    async def query(self, text):
        from psycopg import Error

        from tank.util import canonical_json

        async with self.world.repo._pool.connection() as connection:
            try:
                await connection.execute("SET TRANSACTION READ ONLY")
                found = await (await connection.execute(text)).fetchmany(ROWS)
                return canonical_json(found)
            except Error as error:
                return f"{type(error).__name__}: {error}"
            finally:
                await connection.rollback()

    async def use(self, name, arguments):
        if name == READ["name"]:
            return self.sheets.get(arguments.get("token_id"), "")
        if name == QUERY["name"]:
            return await self.query(arguments.get("query", ""))
        number = len(self.calls) + 1
        status, shown, stored = await self.world.call(number, name, arguments)
        self.record(name, arguments, status=status, shown=shown, result=stored, name=f"{name}_{number}")
        print(number, name, status, flush=True)
        return json.dumps(shown, ensure_ascii=False)

    async def turn(self):
        heard, self.world.transport.heard = self.world.transport.heard, []
        for text in heard:
            self.input.append({"role": "user", "content": [{"type": "input_text", "text": text}]})
        for _ in range(MOST):
            started = real.monotonic()
            output = await self.ask()
            self.input += output
            self.log += output
            asked = [entry for entry in output if entry["type"] == "function_call"]
            await self.follow(real.monotonic() - started)
            for entry in asked:
                text = await self.use(entry["name"], json.loads(entry["arguments"]))
                self.input.append(
                    {"type": "function_call_output", "call_id": entry["call_id"], "output": text}
                )
            if not asked:
                return
        raise RuntimeError("The turn does not end")


async def session(case, clock, repo, folder, reference, options):
    known = python_world.market_rows.moment
    world = python_world.World(case, clock, repo, folder)
    try:
        await world.prepare()
        clock.now = known(case["items"][0]["known_at"])
        await world.start()
        analyst = Analyst(world, reference, options, case["sheets"])
        for number, item in enumerate(case["items"]):
            await world.reach(max(clock.now, known(item["known_at"])))
            key = world.refs[item["ref"]]
            await world.message(await world.incoming("ITEM_ADDED" if number else "NEW_ITEM", key))
            analyst.record("@item", {"item_id": key})
            await analyst.turn()
            for _ in range(2):
                await analyst.follow(60)
        await world.finish_turn(world.session)
        return world, analyst
    finally:
        await world.close()


async def play(options, reference, clock):
    import python_result
    from postgres_helpers import PostgresTemplate

    case = json.loads(options.case.read_text())
    template = PostgresTemplate()
    try:
        with python_world.data_folder() as folder:
            async with template.repository(python_world.admin_url()) as repo:
                world, analyst = await session(case, clock, repo, Path(folder), reference, options)
                document = await python_result.collect(world, analyst.calls)
    finally:
        await template.close()
    write(options.output, case, world, analyst.calls, document)
    (options.output / "transcript.json").write_text(json.dumps(analyst.log, ensure_ascii=False, indent=1))


def main():
    parser = argparse.ArgumentParser(
        description="Let the live model play the news of a case on the Python code."
    )
    parser.add_argument("case", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--reference", type=Path, required=True)
    parser.add_argument("--model", default="gpt-6.1-sol")
    options = parser.parse_args()
    options.case, options.output = options.case.resolve(), options.output.resolve()
    reference = options.reference.resolve()
    clock = python_world.freeze(reference)
    python_world.Transport = Listener
    asyncio.run(play(options, reference, clock))


if __name__ == "__main__":
    main()
