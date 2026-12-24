import errno
import json
import os
import stat
import sys
import tempfile

CHUNK = 1 << 20
CONTINUATION = bytes(range(0x80, 0xC0))
SURROGATES = bytes(range(0xF0, 0x100))


def source(path):
    handle = os.open(path, os.O_RDONLY | os.O_NONBLOCK)
    info = os.fstat(handle)
    if stat.S_ISDIR(info.st_mode):
        raise IsADirectoryError(errno.EISDIR, os.strerror(errno.EISDIR), path)
    if not stat.S_ISREG(info.st_mode):
        raise OSError(errno.EINVAL, "Not a regular file", path)
    return os.fdopen(handle, "rb")


def read(path, limit):
    limit = int(limit)
    with source(path) as file:
        if limit >= 0 and os.fstat(file.fileno()).st_size > limit:
            raise OSError(errno.EFBIG, os.strerror(errno.EFBIG), path)
        sent = 0
        while chunk := file.read(CHUNK):
            sent += len(chunk)
            if 0 <= limit < sent:
                raise OSError(errno.EFBIG, os.strerror(errno.EFBIG), path)
            sys.stdout.buffer.write(chunk)
        sys.stdout.buffer.flush()


def units(chunk):
    return len(chunk.translate(None, CONTINUATION)) + len(chunk) - len(chunk.translate(None, SURROGATES))


def view(path, keep):
    keep, extra = int(keep), 0
    with source(path) as file:
        while chunk := file.read(CHUNK):
            sys.stdout.buffer.write(chunk[:keep])
            extra += units(chunk[keep:])
            keep = max(keep - len(chunk), 0)
        sys.stdout.buffer.flush()
    print(json.dumps(extra), file=sys.stderr)


def lines(path, end):
    left, extra = int(end), 0
    with source(path) as file:
        while chunk := file.read(CHUNK):
            found = chunk.count(b"\n")
            if found < left:
                sys.stdout.buffer.write(chunk)
                left -= found
                continue
            at = 0
            for _ in range(left):
                at = chunk.index(b"\n", at) + 1
            sys.stdout.buffer.write(chunk[:at])
            extra += found - left
            left = 0
        sys.stdout.buffer.flush()
    print(json.dumps(extra), file=sys.stderr)


def store(path, chunks, read_only):
    target = os.path.realpath(path)
    parent = os.path.dirname(target)
    os.makedirs(parent, exist_ok=True)
    try:
        info = os.stat(target)
    except FileNotFoundError:
        mask = os.umask(0)
        os.umask(mask)
        mode = 0o666 & ~mask
    else:
        if stat.S_ISDIR(info.st_mode):
            raise IsADirectoryError(errno.EISDIR, os.strerror(errno.EISDIR), path)
        if not stat.S_ISREG(info.st_mode):
            raise OSError(errno.EINVAL, "Not a regular file", path)
        mode = stat.S_IMODE(info.st_mode)
    handle, temporary = tempfile.mkstemp(prefix=".tank-write-", dir=parent)
    try:
        with os.fdopen(handle, "wb") as file:
            for chunk in chunks:
                file.write(chunk)
            file.flush()
            os.fchmod(file.fileno(), 0o444 if read_only else mode)
            os.fsync(file.fileno())
        os.replace(temporary, target)
    except BaseException:
        os.unlink(temporary)
        raise
    folder = os.open(parent, os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(folder)
    finally:
        os.close(folder)


def received(size):
    left = size
    while left:
        chunk = sys.stdin.buffer.read(min(left, CHUNK))
        if not chunk:
            raise EOFError(f"The content ended {left} bytes early")
        left -= len(chunk)
        yield chunk


def write(path, size, access):
    store(path, received(int(size)), access == "ro")


def edit(path):
    request = json.load(sys.stdin)
    old, new = request["old"].encode(), request["new"].encode()
    with source(path) as file:
        content = file.read()
    count = content.count(old) if old else max(len(content.decode("utf-8", "replace")) - 1, 0)
    if (old and count == 0) or (count > 1 and not request["all"]):
        print(json.dumps({"count": count, "written": False}))
        return
    if not old:
        content = new + content
    elif request["all"]:
        content = content.replace(old, new)
    else:
        content = content.replace(old, new, 1)
    store(path, [content], False)
    print(json.dumps({"count": count, "written": True}))


def exists(path):
    print(json.dumps(os.path.exists(path)))


if __name__ == "__main__":
    try:
        {"read": read, "view": view, "lines": lines, "write": write, "edit": edit, "exists": exists}[sys.argv[1]](*sys.argv[2:])
    except Exception as error:
        sys.stdout.flush()
        print(json.dumps({"kind": type(error).__name__, "errno": getattr(error, "errno", None), "text": str(error)}), file=sys.stderr)
        sys.exit(3)
