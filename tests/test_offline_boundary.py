"""The boundary tests never attempt an actual external connection."""

import socket

import conftest as policy
import pytest


def test_operator_environment_is_removed_by_name():
    environment = {
        "TANK_TELEGRAM_TOKEN": "FAKE-operator",
        "OPENAI_API_KEY": "FAKE-operator",
        "PGPASSWORD": "FAKE-operator",
        "HTTPS_PROXY": "FAKE-operator",
        "SSH_AUTH_SOCK": "FAKE-agent-socket",
        "DOCKER_HOST": "FAKE-remote-daemon",
        "NETRC": "FAKE-netrc-path",
        "PATH": "/fake/bin",
    }
    policy.scrub_inherited_environment(environment)
    assert set(environment) == {"PATH"}


def test_external_connect_is_rejected_before_native_socket(monkeypatch):
    def forbidden_native(*args):
        raise AssertionError("native external socket must never be called")

    monkeypatch.setattr(policy, "_ORIGINAL_CONNECT", forbidden_native)
    monkeypatch.setattr(policy, "_ORIGINAL_CONNECT_EX", forbidden_native)
    with socket.socket() as sock:
        with pytest.raises(policy.OfflineNetworkError):
            sock.connect(("203.0.113.10", 443))
        with pytest.raises(policy.OfflineNetworkError):
            sock.connect_ex(("203.0.113.10", 443))


def test_external_dns_is_rejected_before_resolver(monkeypatch):
    def forbidden_native(*args, **kwargs):
        raise AssertionError("native external DNS must never be called")

    monkeypatch.setattr(policy, "_ORIGINAL_GETADDRINFO", forbidden_native)
    with pytest.raises(policy.OfflineNetworkError):
        socket.getaddrinfo("offline-boundary.invalid", 443)


def test_loopback_and_unix_remain_available():
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        listener.listen(1)
        with socket.create_connection(listener.getsockname(), timeout=1):
            connection, _ = listener.accept()
            connection.close()
    left, right = socket.socketpair()
    left.close()
    right.close()


def test_external_udp_is_rejected_before_native_socket(monkeypatch):
    def forbidden_native(*args):
        raise AssertionError("native external UDP must never be called")

    monkeypatch.setattr(policy, "_ORIGINAL_SENDTO", forbidden_native)
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock, pytest.raises(policy.OfflineNetworkError):
        sock.sendto(b"synthetic", ("203.0.113.10", 53))


def test_home_lookup_is_synthetic(monkeypatch):
    from pathlib import Path

    assert Path.home() == policy._OFFLINE_HOME
    assert str(policy._OFFLINE_HOME) in __import__("os").environ["CODEX_HOME"]


@pytest.mark.skipif(not hasattr(socket.socket, "sendmsg"), reason="platform has no sendmsg")
def test_external_sendmsg_is_rejected_before_native_socket(monkeypatch):
    def forbidden_native(*args):
        raise AssertionError("native external sendmsg must never be called")

    monkeypatch.setattr(policy, "_ORIGINAL_SENDMSG", forbidden_native)
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock, pytest.raises(policy.OfflineNetworkError):
        sock.sendmsg([b"synthetic"], [], 0, ("203.0.113.10", 53))


def test_known_operator_auth_path_is_blocked_before_file_open(monkeypatch):
    def forbidden_native(*args, **kwargs):
        raise AssertionError("operator file must never be opened")

    monkeypatch.setattr(policy, "_ORIGINAL_OPEN", forbidden_native)
    with pytest.raises(policy.OfflineCredentialError), open("/codex-auth/auth.json"):
        pass
