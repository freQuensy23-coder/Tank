import argparse
import asyncio
import json
import traceback
from pathlib import Path

import python_world
from run_python import write


async def played(paths, output, clock):
    import python_result
    from postgres_helpers import PostgresTemplate

    template = PostgresTemplate()
    try:
        for path in paths:
            target = output / path.stem
            if (target / "python.json").exists():
                continue
            case = json.loads(path.read_text())
            try:
                with python_world.data_folder() as folder:
                    async with template.repository(python_world.admin_url()) as repo:
                        world, calls = await python_world.play(case, clock, repo, Path(folder))
                        document = await python_result.collect(world, calls)
                        write(target, case, world, calls, document)
                print(path.stem, len(calls), flush=True)
            except Exception:
                print(path.stem, "FAILED", traceback.format_exc(), flush=True)
    finally:
        await template.close()


def main():
    parser = argparse.ArgumentParser(description="Play many comparison cases with the Python service code.")
    parser.add_argument("cases", type=Path, nargs="+")
    parser.add_argument("--output", type=Path, required=True, help="folder with one folder per case")
    parser.add_argument("--reference", type=Path, default=Path(__file__).resolve().parents[2])
    options = parser.parse_args()
    paths, output = [path.resolve() for path in options.cases], options.output.resolve()
    clock = python_world.freeze(options.reference.resolve())
    asyncio.run(played(paths, output, clock))


if __name__ == "__main__":
    main()
