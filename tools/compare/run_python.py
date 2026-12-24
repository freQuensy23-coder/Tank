import argparse
import asyncio
import json
from pathlib import Path

import python_world


async def played(case, clock):
    from postgres_helpers import PostgresTemplate

    template = PostgresTemplate()
    try:
        with python_world.data_folder() as folder:
            async with template.repository(python_world.admin_url()) as repo:
                world, calls = await python_world.play(case, clock, repo, Path(folder))
                import python_result

                return calls, world, await python_result.collect(world, calls)
    finally:
        await template.close()


def write(output, case, world, calls, document):
    renamed = [{**item, "ref": world.refs[item["ref"]]} for item in case["items"]]
    case.pop("steps")
    case |= {"items": renamed, "messages": world.inputs, "calls": calls}
    output.mkdir(parents=True, exist_ok=True)
    for name, value in (
        ("case.json", case),
        ("evaluations.json", world.evaluations),
        ("python.json", document),
    ):
        (output / name).write_text(json.dumps(value, ensure_ascii=False, separators=(",", ":")))


def main():
    parser = argparse.ArgumentParser(description="Play a comparison case with the Python service code.")
    parser.add_argument("case", type=Path)
    parser.add_argument("output", type=Path, help="folder for python.json and the case with recorded calls")
    parser.add_argument("--reference", type=Path, default=Path(__file__).resolve().parents[2])
    options = parser.parse_args()
    case = json.loads(options.case.read_text())
    output = options.output.resolve()
    clock = python_world.freeze(options.reference.resolve())
    calls, world, document = asyncio.run(played(case, clock))
    write(output, case, world, calls, document)
    print(output)


if __name__ == "__main__":
    main()
