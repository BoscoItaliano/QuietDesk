#!/usr/bin/env python3
import atexit
import json
import os
import re
import shlex
import shutil
import subprocess
import sys
import time
import xml.etree.ElementTree as ET
from urllib.parse import urlparse

cfg = json.loads(sys.stdin.readline())
adb = shutil.which("adb")
serial = os.environ.get("QUIETDESK_FIELD_CAMERA_SERIAL", "emulator-5568")
if not adb or not re.fullmatch(r"emulator-\d+", serial):
    raise SystemExit("This UI fixture requires its isolated Android emulator")
package = "local.quietdesk.mobile.rwp74"

def call(*args):
    try:
        return subprocess.check_output([adb, "-s", serial, *args], stderr=subprocess.STDOUT, timeout=25).decode()
    except subprocess.CalledProcessError as error:
        raise RuntimeError(error.output.decode().strip()) from error

def shell(*args):
    return call("shell", shlex.join(map(str, args)))

if call("emu", "avd", "name").splitlines()[0].strip() != "QuietDesk_RWP74":
    raise SystemExit("The fixture requires a disposable AVD named QuietDesk_RWP74")

def cleanup():
    shell("am", "force-stop", package)
    for port in forwarded:
        call("reverse", "--remove", f"tcp:{port}")

forwarded = []
atexit.register(cleanup)

def emit(event):
    print(json.dumps(event), flush=True)

def nodes():
    try:
        path = "/data/local/tmp/rwp74-ui.xml"
        result = shell("uiautomator", "dump", path)
        if "dumped to" not in result:
            return []
        data = call("exec-out", "cat", path)
        return list(ET.fromstring(data).iter("node"))
    except (ET.ParseError, RuntimeError, subprocess.TimeoutExpired):
        time.sleep(1)
        return []

def locate(predicate, label, timeout=20):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        for node in nodes():
            if predicate(node):
                return node
    raise RuntimeError("Missing UI element " + label)

def text_matches(node, label):
    return node.get("text") == label or node.get("content-desc") == label

def tap(node):
    l, t, r, b = map(int, re.findall(r"\d+", node.get("bounds")))
    shell("input", "tap", (l+r)//2, (t+b)//2)

def hold(label, duration):
    node = locate(lambda n: text_matches(n, label), label)
    l, t, r, b = map(int, re.findall(r"\d+", node.get("bounds")))
    x, y = (l+r)//2, (t+b)//2
    shell("input", "swipe", x, y, x, y, duration)

def hit(label):
    print("UI step: " + label, file=sys.stderr, flush=True)
    tap(locate(lambda node: text_matches(node, label), label))

def type_into(label, value):
    hit(label)
    time.sleep(0.4)
    shell("input", "text", value.replace(" ", "%s"))
    shell("input", "keyevent", "KEYCODE_BACK")

def wait_prefix(prefix):
    print("UI state: " + prefix, file=sys.stderr, flush=True)
    return locate(lambda node: node.get("text", "").startswith(prefix), prefix)

for port in [urlparse(cfg["url"]).port, int(cfg["relay"].rsplit(":", 1)[1])]:
    call("reverse", f"tcp:{port}", f"tcp:{port}")
    forwarded.append(port)
if "Success" not in shell("pm", "clear", package):
    raise RuntimeError("Install the isolated local.quietdesk.mobile.rwp74 APK first")
shell("cmd", "locale", "set-app-locales", package, "--locales", "en-US")
shell("cmd", "window", "user-rotation", "lock", "0")
shell("am", "start", "-W", "-n", package + "/local.quietdesk.mobile.MainActivity")
hit("Settings")
hit("账号")
type_into("https://", cfg["url"])
hit("连接服务器")
locate(lambda n: cfg["pin"] in n.get("text", "").replace(":", "").lower(), "fixture certificate pin")
hit("信任")
wait_prefix(cfg["url"])
type_into("用户名或邮箱", cfg["user"])
type_into("密码", cfg["password"])
hit("登录")
hit("临时协助")

hit("现场摄像协助")
if cfg["mode"] == "denial":
    type_into("协助码", cfg["code"])
    hit("使用协助码")
else:
    hit("生成协助码")
    assigned = wait_prefix("发给技术员的协助码").get("text")
    emit(assigned.split()[-1])

identity = wait_prefix("请核对技术员身份")
assert cfg["user"] in identity.get("text")
assert not any(text_matches(n, "共享画面") for n in nodes())
emit("confirm")
if cfg["mode"] == "denial":
    hit("拒绝邀请")
    wait_prefix("已拒绝摄像协助")
    emit("denied")
    sys.exit()

hit("同意并开始共享后置摄像头")
if cfg["mode"] == "app-permission":
    tap(locate(lambda n: n.get("resource-id", "").endswith(":id/permission_deny_button"), "deny camera permission"))
    wait_prefix("应用的相机权限未获准，共享未启动")
    assert not any(text_matches(n, "共享画面") for n in nodes())
    emit("permission-denied")
    sys.exit()

tap(locate(lambda n: n.get("resource-id", "").endswith(":id/permission_allow_foreground_only_button"), "grant camera permission"))
emit("approved")
wait_prefix("后置摄像头正在共享")
hit("冻结画面")
locate(lambda n: text_matches(n, "冻结画面，1 个标记"), "one mark on Android")
time.sleep(5.5)
locate(lambda n: text_matches(n, "冻结画面，1 个标记"), "frozen mark retained past the Mac camera watchdog")
hit("恢复实时画面")
wait_prefix("后置摄像头正在共享")
assert not any(text_matches(n, "冻结画面，1 个标记") for n in nodes())
emit("cleared")

if cfg["mode"] in ("voice", "voice-denial"):
    hit("开启双向语音")
    if cfg["mode"] == "voice":
        uid = shell("cmd", "package", "list", "packages", "-U", package).split("uid:")[-1].strip()
        # The isolated fixture has no other audio lane in this activity.
        end = time.monotonic() + 8
        while time.monotonic() < end:
            audio = shell("dumpsys", "audio")
            if any(uid in line and "state:started" in line and "AudioTrack" in line for line in audio.splitlines()):
                break
            time.sleep(0.2)
        else:
            players = [line for line in audio.splitlines() if "AudioPlaybackConfiguration" in line and uid in line]
            print("Android field audio players: " + repr(players), file=sys.stderr, flush=True)
            raise RuntimeError("Mac Opus did not start the Android field AudioTrack")
        emit("mac-audiotrack-started")
    hold("按住说话", 250)
    if cfg["mode"] == "voice-denial":
        tap(locate(lambda n: n.get("resource-id", "").endswith(":id/permission_deny_button"), "deny microphone permission"))
        wait_prefix("麦克风未获准，可继续摄像协助。")
    else:
        tap(locate(lambda n: n.get("resource-id", "").endswith(":id/permission_allow_foreground_only_button"), "grant microphone permission"))
        wait_prefix("麦克风已授权，请重新按住说话。")
        playback = shell("dumpsys", "audio")
        assert not any(uid in line and "state:started" in line and "AudioTrack" in line
                       for line in playback.splitlines()), "AudioTrack survived the Mac's release"
        hold("按住说话", 1400)
        time.sleep(0.8)
        hit("关闭双向语音")
        time.sleep(0.3)
        hit("开启双向语音")
        hold("按住说话", 1400)
        time.sleep(0.8)
        hit("关闭双向语音")
    wait_prefix("后置摄像头正在共享")
    emit("voice-ended-camera-live")
else:
    assert not any(text_matches(n, "开启双向语音") for n in nodes())

if cfg["mode"] == "device-permission":
    shell("cmd", "sensor_privacy", "enable", "0", "camera")
    try:
        wait_prefix("相机访问已关闭或画面中断，共享已停止")
        assert not any(text_matches(n, "共享画面") for n in nodes())
    finally:
        shell("cmd", "sensor_privacy", "disable", "0", "camera")
    emit("device-stopped")
else:
    shell("input", "keyevent", "KEYCODE_HOME")
    time.sleep(1)
    shell("am", "start", "-W", "-n", package + "/local.quietdesk.mobile.MainActivity")
    wait_prefix("已离开现场摄像页面")
    assert not any(text_matches(n, "共享画面") for n in nodes())
    emit("background-stopped")


if cfg["mode"] == "voice" and cfg.get("reconnect") == "true":
    assert json.loads(sys.stdin.readline()) == "reconnect"
    hit("生成协助码")
    assigned = wait_prefix("发给技术员的协助码").get("text")
    emit(assigned.split()[-1])
    wait_prefix("请核对技术员身份")
    emit("confirm")
    hit("同意并开始共享后置摄像头")
    emit("approved")
    wait_prefix("后置摄像头正在共享")
    view = nodes()
    assert any(text_matches(n, "开启双向语音") for n in view)
    assert not any(text_matches(n, "按住说话") for n in view)
    hit("停止")
    emit("reconnected-view-only")
