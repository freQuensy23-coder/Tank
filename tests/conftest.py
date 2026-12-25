"""Credential-free, offline-by-default pytest boundary."""

import atexit
import builtins
import io
import ipaddress
import os
import re
import socket
import sys
import tempfile
from pathlib import Path

import pytest


def scrub_inherited_environment(environment):
    """Inspect names only; discard operator configuration without reading values."""
    for name in tuple(environment):
        upper = name.upper()
        if (
            upper in {"NETRC", "DBUS_SESSION_BUS_ADDRESS", "NPM_CONFIG_USERCONFIG", "CURL_HOME"}
            or upper.startswith(
                (
                    "TANK_",
                    "PG",
                    "OPENAI_",
                    "ANTHROPIC_",
                    "CODEX_",
                    "AWS_",
                    "AZURE_",
                    "GOOGLE_",
                    "GCP_",
                    "GIT_",
                    "KRB5",
                    "DOCKER_",
                )
            )
            or re.search(
                r"(?:TOKEN|PASSWORD|PASSFILE|SECRET|CREDENTIAL|API_KEY|ACCESS_KEY|PRIVATE_KEY|AUTH|ASKPASS|SSH_AGENT|KEYCHAIN|KEYLOG|PROXY)",
                upper,
            )
        ):
            del environment[name]


scrub_inherited_environment(os.environ)


_operator_home = Path.home()
_OFFLINE_HOME = Path(tempfile.mkdtemp(prefix="tank-pytest-offline-home-"))
os.environ.update(
    HOME=str(_OFFLINE_HOME),
    CODEX_HOME=str(_OFFLINE_HOME / ".codex"),
    XDG_CONFIG_HOME=str(_OFFLINE_HOME / "config"),
    XDG_CACHE_HOME=str(_OFFLINE_HOME / "cache"),
    XDG_DATA_HOME=str(_OFFLINE_HOME / "data"),
    GIT_CONFIG_GLOBAL=os.devnull,
    GIT_CONFIG_NOSYSTEM="1",
)


def _cleanup_home():
    import shutil

    shutil.rmtree(_OFFLINE_HOME, ignore_errors=True)


atexit.register(_cleanup_home)
_ORIGINAL_CONNECT = socket.socket.connect
_ORIGINAL_CONNECT_EX = socket.socket.connect_ex
_ORIGINAL_GETADDRINFO = socket.getaddrinfo
_ORIGINAL_SENDTO = socket.socket.sendto
_ORIGINAL_SENDMSG = getattr(socket.socket, "sendmsg", None)


class OfflineNetworkError(RuntimeError):
    pass


class OfflineCredentialError(RuntimeError):
    pass


_ORIGINAL_OPEN = builtins.open
_ORIGINAL_IO_OPEN = io.open
_PROTECTED_CREDENTIAL_ROOTS = (
    Path("/run/secrets"),
    Path("/codex-auth"),
    _operator_home / ".aws",
    _operator_home / ".azure",
    _operator_home / ".ssh",
)
_PROTECTED_CREDENTIAL_FILES = {
    _operator_home / ".codex" / "auth.json",
    _operator_home / ".netrc",
    _operator_home / ".pgpass",
    _operator_home / ".config" / "gcloud" / "application_default_credentials.json",
    Path.cwd() / ".env",
}


def _check_credential_file(file, mode):
    if isinstance(file, int) or not isinstance(file, (str, bytes, os.PathLike)):
        return
    if "r" not in mode and "+" not in mode:
        return
    path = Path(os.fsdecode(file)).resolve(strict=False)
    if path in {p.resolve(strict=False) for p in _PROTECTED_CREDENTIAL_FILES} or any(
        path == root.resolve(strict=False) or root.resolve(strict=False) in path.parents
        for root in _PROTECTED_CREDENTIAL_ROOTS
    ):
        raise OfflineCredentialError("pytest offline policy blocked an operator credential path")


def _open(file, mode="r", *args, **kwargs):
    _check_credential_file(file, mode)
    return _ORIGINAL_OPEN(file, mode, *args, **kwargs)


def _io_open(file, mode="r", *args, **kwargs):
    _check_credential_file(file, mode)
    return _ORIGINAL_IO_OPEN(file, mode, *args, **kwargs)


builtins.open = _open
io.open = _io_open


def permitted_host(host):
    if isinstance(host, bytes):
        host = host.decode("ascii")
    normalized = str(host).casefold().rstrip(".")
    if normalized in {"localhost", ""}:
        return True
    try:
        return ipaddress.ip_address(normalized.split("%", 1)[0]).is_loopback
    except ValueError:
        return False


def check_address(sock, address):
    if sock.family == socket.AF_UNIX:
        return
    if (
        sock.family in (socket.AF_INET, socket.AF_INET6)
        and isinstance(address, tuple)
        and permitted_host(address[0])
    ):
        return
    raise OfflineNetworkError("pytest offline policy blocked a non-allowlisted socket destination")


def _connect(sock, address):
    check_address(sock, address)
    return _ORIGINAL_CONNECT(sock, address)


def _connect_ex(sock, address):
    check_address(sock, address)
    return _ORIGINAL_CONNECT_EX(sock, address)


def _sendto(sock, data, *args):
    if not args:
        raise TypeError("sendto requires a destination")
    check_address(sock, args[-1])
    return _ORIGINAL_SENDTO(sock, data, *args)


def _sendmsg(sock, buffers, ancdata=(), flags=0, address=None):
    if address is not None:
        check_address(sock, address)
    elif sock.family in (socket.AF_INET, socket.AF_INET6):
        check_address(sock, sock.getpeername())
    return _ORIGINAL_SENDMSG(sock, buffers, ancdata, flags, address)


def _getaddrinfo(host, *args, **kwargs):
    if host is not None and not permitted_host(host):
        raise OfflineNetworkError("pytest offline policy blocked external DNS resolution")
    return _ORIGINAL_GETADDRINFO(host, *args, **kwargs)


socket.socket.connect = _connect
socket.socket.connect_ex = _connect_ex
socket.getaddrinfo = _getaddrinfo
socket.socket.sendto = _sendto
if _ORIGINAL_SENDMSG is not None:
    socket.socket.sendmsg = _sendmsg


@pytest.fixture(autouse=True)
def offline_credentials(monkeypatch, tmp_path):
    """Synthetic default locations; explicit constructor/fake env values still win."""
    synthetic_home = tmp_path / "offline-home"
    synthetic_home.mkdir()
    monkeypatch.setenv("HOME", str(synthetic_home))
    monkeypatch.setenv("CODEX_HOME", str(synthetic_home / ".codex"))
    monkeypatch.setattr(sys.modules[__name__], "_OFFLINE_HOME", synthetic_home)
