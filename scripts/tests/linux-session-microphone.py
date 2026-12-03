"""Ubuntu 24.04 X11 fixture. Run with an unprivileged synthetic graphical login."""

import array
import hashlib
import json
import math
import os
from pathlib import Path
import re
import shutil
import socket
import subprocess as sp
import sys
import tempfile
import time
from contextlib import ExitStack, contextmanager

import gi

gi.require_version("Atspi", "2.0")
from gi.repository import Atspi, GLib

BINARY = sys.argv[1]
assert os.getuid() != 0 and os.environ["DISPLAY"].startswith(":")
assert {name for _, name in socket.if_nameindex()} == {"lo"}
assert not Path("/dev/snd").exists()
assert os.environ.get("DBUS_SESSION_BUS_ADDRESS")
Atspi.init()


def eventually(check, description):
    deadline = time.monotonic() + 8
    while time.monotonic() < deadline:
        try:
            if value := check():
                return value
        except (sp.CalledProcessError, GLib.Error, IndexError):
            pass
        time.sleep(0.04)
    raise AssertionError(f"Timed out waiting for {description}")


def xdotool(*args):
    return sp.check_output(["xdotool", *map(str, args)], stderr=sp.DEVNULL).decode().strip()


def accessible(predicate):
    def search(node):
        if predicate(node):
            return node
        for index in range(node.get_child_count()):
            if found := search(node.get_child_at_index(index)):
                return found
        return None

    return search(Atspi.get_desktop(0))


def press(label):
    button = eventually(
        lambda: accessible(lambda node: node.get_name() == label and
                           node.get_state_set().contains(Atspi.StateType.SHOWING)),
        label,
    )
    assert button.get_action_iface().do_action(0)


def nodes(env):
    records = json.loads(sp.check_output(["pw-dump"], env=env, stderr=sp.DEVNULL, timeout=3))
    return [record["info"]["props"] for record in records if record["type"] == "PipeWire:Interface:Node"]


def virtual_source(env):
    return next((node for node in nodes(env)
                 if node.get("node.name", "").startswith("quietdesk_session_mic_")
                 and node.get("media.class") == "Audio/Source"), None)


def end(process):
    if process.poll() is None:
        process.terminate()
        try:
            process.wait(4)
        except sp.TimeoutExpired:
            process.kill()
            process.wait(4)


@contextmanager
def fixture_directory():
    with tempfile.TemporaryDirectory(prefix="quietdesk-mic-") as temp:
        root = Path(temp)
        try:
            yield root
        except Exception:
            for log in root.glob("*.log"):
                if log.stat().st_size:
                    print(f"{log.name}\n{log.read_text(errors='replace')[-2400:]}", file=sys.stderr)
            raise


with fixture_directory() as root, ExitStack() as cleanup:
    config = root / "config"
    (config / "wireplumber/main.lua.d").mkdir(parents=True)
    (config / "wireplumber/main.lua.d/89-fixture.lua").write_text(
        "alsa_monitor.enabled = false\nv4l2_monitor.enabled = false\nlibcamera_monitor.enabled = false\n"
    )
    pipewire = root / "pipewire"
    pipewire.mkdir()
    for name in ("pipewire.conf", "client.conf", "client-rt.conf"):
        shutil.copyfile(Path("/usr/share/pipewire") / name, pipewire / name)
    for name in ("sender", "receiver"):
        (root / name).mkdir(mode=0o700)

    def launch(args, label, **kwargs):
        log = cleanup.enter_context((root / f"{label}.log").open("wb"))
        kwargs.setdefault("stdout", log)
        process = sp.Popen(args, stderr=log, **kwargs)
        cleanup.callback(end, process)
        return process

    def graph(name):
        runtime = root / name
        env = dict(os.environ, XDG_CONFIG_HOME=str(config), XDG_RUNTIME_DIR=str(runtime),
                   PIPEWIRE_RUNTIME_DIR=str(runtime), PIPEWIRE_CONFIG_DIR=str(pipewire),
                   PIPEWIRE_REMOTE="pipewire-0", SDL_AUDIODRIVER="dummy", SDL_VIDEO_ALLOW_SCREENSAVER="1",
                   QUIETDESK_SOFTWARE_DECODE="1", LIBGL_ALWAYS_SOFTWARE="1")
        daemon = launch(["pipewire"], f"{name}-pipewire", env=env)
        eventually(lambda: (runtime / "pipewire-0").is_socket(), f"{name} socket")
        return env, daemon, launch(["wireplumber"], f"{name}-wireplumber", env=env)

    sender, _, _ = graph("sender")
    receiver, receiver_daemon, receiver_manager = graph("receiver")
    flags = ["--rate", "48000", "--channels", "1", "--format", "s16"]
    period = array.array("h", (int(16000 * math.sin(2 * math.pi * 1000 * i / 48000)) for i in range(48)))
    tone = root / "fixture.raw"
    tone.write_bytes(period.tobytes() * 120_000)
    launch(["pw-cat", "--playback", "--target", "0", *flags, "-P",
            '{"media.class":"Audio/Source","node.name":"rwp75_synthetic","node.virtual":true}', "-"],
           "tone", stdin=cleanup.enter_context(tone.open("rb")), env=sender)
    serial = eventually(lambda: next((node["object.serial"] for node in nodes(sender)
                                      if node.get("node.name") == "rwp75_synthetic"), None),
                        "synthetic source")
    assert [node["node.name"] for node in nodes(sender)
            if node.get("media.class") == "Audio/Source"] == ["rwp75_synthetic"]
    assert not any(node.get("media.class") == "Audio/Source" for node in nodes(receiver))

    def pair(source, microphone=True):
        with socket.socket() as reservation:
            reservation.bind(("127.0.0.1", 0))
            port = reservation.getsockname()[1]
        options = ["--session-microphone"] if microphone else []
        host = launch([BINARY, "share", *options, f"127.0.0.1:{port}"],
                      f"host-{port}", env=receiver)
        press("Start sharing")
        regex = r"(?:[0-9A-F]{8}-){7}[0-9A-F]{8}"
        code = eventually(
            lambda: accessible(lambda node: re.search(regex, node.get_name() or "")),
            "one-time code",
        )
        code = re.search(regex, code.get_name()).group()
        viewer = launch([BINARY, "view", "--microphone-source", str(source),
                         "address", "127.0.0.1", str(port)], f"viewer-{port}",
                        env=sender, stdin=sp.PIPE)
        viewer.stdin.write((code + "\n").encode())
        viewer.stdin.close()
        press("Allow view only")
        title = "Mic off" if microphone else "QuietDesk X11.*H.264"
        window = eventually(lambda: xdotool("search", "--onlyvisible", "--name", title).splitlines()[0],
                            "connected view-only session")
        assert "View only" in xdotool("getwindowname", window)
        assert not virtual_source(receiver)
        return host, viewer, window

    def key(window, number):
        xdotool("windowfocus", window, "key", f"ctrl+alt+shift+{number}")

    def record(device):
        output = root / f"recording-{device['object.serial']}.raw"
        consumer = launch(["pw-record", "--target", str(device["object.serial"]), *flags, "-"],
                          f"capture-{device['object.serial']}", env=receiver,
                          stdout=cleanup.enter_context(output.open("wb")))
        return consumer, output

    def verify_tone(output):
        eventually(lambda: output.stat().st_size >= 48000, "48 KB of app-recorded bytes")
        time.sleep(0.25)
        data = output.read_bytes()[-19200:]
        samples = array.array("h", data)
        rms = math.sqrt(sum(x * x for x in samples) / len(samples))
        spectral = abs(sum(x * complex(math.cos(2 * math.pi * i / 48), math.sin(2 * math.pi * i / 48))
                           for i, x in enumerate(samples))) / len(samples)
        assert rms > 6000 and spectral > 4500, (rms, spectral)
        print(f"Consumer 1 kHz component {spectral:.1f}, RMS {rms:.1f}, sha256 {hashlib.sha256(data).hexdigest()}")

    host, viewer, window = pair(serial)
    key(window, 7)
    eventually(lambda: "awaiting remote approval" in xdotool("getwindowname", window), "pending consent")
    assert not virtual_source(receiver)
    press("Decline microphone")
    eventually(lambda: "Mic stopped" in xdotool("getwindowname", window), "decline")
    assert not virtual_source(receiver)
    key(window, 7)
    press("Allow microphone")
    device = eventually(lambda: virtual_source(receiver), "selectable virtual microphone")
    assert device["node.description"] == "QuietDesk Session Microphone"
    consumer, output = record(device)
    verify_tone(output)

    key(window, 8)
    eventually(lambda: "Mic muted" in xdotool("getwindowname", window), "sender mute")
    before = output.stat().st_size
    eventually(lambda: output.stat().st_size >= before + 96000, "one second of muted recording")
    assert not any(output.read_bytes()[-19200:])
    print("Consumer received digital silence while muted")
    key(window, 8)
    time.sleep(0.6)
    verify_tone(output)

    press("Stop microphone")
    eventually(lambda: not virtual_source(receiver), "node removal after remote revoke")
    time.sleep(0.3)
    size = output.stat().st_size
    time.sleep(0.4)
    assert output.stat().st_size == size
    print("Remote revoke removed node and stopped new app samples")
    end(consumer)
    end(viewer)
    end(host)

    host, viewer, window = pair(serial)
    key(window, 7)
    press("Allow microphone")
    eventually(lambda: virtual_source(receiver), "node after fresh consent")
    end(receiver_daemon)
    eventually(lambda: "Mic stopped" in xdotool("getwindowname", window), "remote PipeWire loss")
    end(receiver_manager)
    receiver, _, _ = graph("receiver")
    assert not virtual_source(receiver)
    key(window, 7)
    press("Allow microphone")
    device = eventually(lambda: virtual_source(receiver), "source after renewed consent")
    consumer, output = record(device)
    verify_tone(output)
    key(window, 7)
    eventually(lambda: not virtual_source(receiver), "node removal after viewer revoke")
    end(consumer)
    key(window, 7)
    press("Allow microphone")
    eventually(lambda: virtual_source(receiver), "source after viewer renewed consent")
    end(viewer)
    eventually(lambda: not virtual_source(receiver), "node removal after viewer exit")
    end(host)
    print("New pairing and daemon restart required fresh consent; viewer revoke and exit removed nodes")

    host, viewer, window = pair(9223372036854775807)
    key(window, 7)
    press("Allow microphone")
    eventually(lambda: "PipeWire mic unavailable" in xdotool("getwindowname", window),
               "unavailable explicit source")
    eventually(lambda: not virtual_source(receiver), "no virtual node after missing source")
    print("Missing source failed closed despite an available synthetic fallback")

    end(viewer)
    end(host)

    host, viewer, window = pair(serial, microphone=False)
    key(window, 7)
    assert "Mic " not in xdotool("getwindowname", window)
    assert not virtual_source(receiver)
    print("Ordinary share kept the video path and did not negotiate a microphone")
