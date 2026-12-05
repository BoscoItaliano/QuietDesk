import os
from pathlib import Path
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
ADMIN = "https://admin.example"
HEADSCALE = "https://headscale.example"


class NodeEnrollmentTests(unittest.TestCase):
    def run_installer(self, directory, statuses, redeem_status=204, healthy=True, reason=""):
        installer = directory / "install.sh"
        source = (ROOT / "server/deploy/enroll-node.sh").read_text()
        installer.write_text(source.replace("/var/lib/quietdesk-node-enrollment/$project",
                                            str(directory / "state")))
        tools = {
            "uname": "echo Linux",
            "id": "echo 0",
            "flock": "exit 0",
            "sleep": "exit 0",
            "docker": """
case "$1 $2" in
    'container inspect') [ -e "$FIXTURE/container" ] ;;
    'run -d')
        touch "$FIXTURE/container"
        echo 'Status: Downloaded newer image for headscale/headscale' >&2
        ;;
    'inspect -f')
        case "$3" in
            *Config.Labels*) echo quietdesk-enrolled-headscale ;;
            *) echo 'Container status: restarting (exit code 1)' ;;
        esac
        ;;
    'exec quietdesk-enrolled-headscale')
        case "$4" in
            health) [ "$HEALTHY" = 1 ] ;;
            apikeys) echo 'fake-management-key' ;;
        esac
        ;;
esac
""",
            "curl": """
out=''
url=''
headers=''
while [ "$#" -gt 0 ]; do
    case "$1" in
        -o) out="$2"; shift ;;
        -D) headers="$2"; shift ;;
        https://*) url="$1" ;;
    esac
    shift
done
printf '%s\n' "$url" >>"$FIXTURE/requests"
case "$url" in
    */headscale-config) echo 'fixture: true' >"$out" ;;
    */version)
        status="$(head -n 1 "$FIXTURE/statuses")"
        if [ -n "$status" ]; then
            sed '1d' "$FIXTURE/statuses" >"$FIXTURE/remaining"
            mv "$FIXTURE/remaining" "$FIXTURE/statuses"
        fi
        printf '%s' "${status:-502}"
        ;;
    */redeem)
        printf 'HTTP/2 %s\r\nx-quietdesk-enrollment-reason: %s\r\n\r\n' \
            "$REDEEM_STATUS" "$REDEEM_REASON" >"$headers"
        printf '%s' "$REDEEM_STATUS"
        ;;
    *) exit 99 ;;
esac
""",
        }
        for name, body in tools.items():
            executable = directory / name
            executable.write_text("#!/bin/sh\n" + body + "\n")
            executable.chmod(0o755)
        (directory / "statuses").write_text("".join(f"{status}\n" for status in statuses))
        environment = {**os.environ, "PATH": f"{directory}{os.pathsep}{os.environ['PATH']}",
                       "FIXTURE": str(directory), "TMPDIR": str(directory),
                       "REDEEM_STATUS": str(redeem_status), "HEALTHY": str(int(healthy)),
                       "REDEEM_REASON": reason}
        result = subprocess.run(["sh", str(installer), "headscale", ADMIN, HEADSCALE],
                                input="fake-ticket\n", env=environment, capture_output=True,
                                text=True, timeout=10)
        self.assertNotIn("fake-ticket", result.stderr + result.stdout)
        self.assertNotIn("fake-management-key", result.stderr + result.stdout)
        return result

    def test_public_proxy_unready_does_not_submit_ticket_and_can_resume(self):
        with tempfile.TemporaryDirectory() as fixture:
            directory = Path(fixture)
            result = self.run_installer(directory, [502] * 6)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(f"GET {HEADSCALE}/version (HTTP 502)", result.stderr)
            self.assertIn("did not redeem the ticket", result.stderr)
            self.assertFalse((directory / "state/enrolled").exists())
            self.assertEqual((directory / "requests").read_text().splitlines(),
                             [f"{ADMIN}/node-enrollment/headscale-config"] + [f"{HEADSCALE}/version"] * 6)

            result = self.run_installer(directory, [503, 200])
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual((directory / "requests").read_text().splitlines()[-3:],
                             [f"{HEADSCALE}/version"] * 2 + [f"{ADMIN}/node-enrollment/redeem"])
            self.assertTrue((directory / "state/enrolled").exists())
            self.assertFalse((directory / "state/headscale.key").exists())

    def test_admin_502_after_healthy_proxy_does_not_repeat_post(self):
        with tempfile.TemporaryDirectory() as fixture:
            directory = Path(fixture)
            result = self.run_installer(directory, [200], redeem_status=502,
                                        reason="headscale_node_api_http_401")
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(f"POST {ADMIN}/node-enrollment/redeem (HTTP 502)", result.stderr)
            self.assertIn("QuietDesk enrollment reason: headscale_node_api_http_401", result.stderr)
            self.assertIn("ticket may already have been consumed", result.stderr)
            self.assertIn("Downloaded newer image", result.stderr)
            self.assertEqual((directory / "requests").read_text().splitlines().count(
                f"{ADMIN}/node-enrollment/redeem"), 1)
            self.assertFalse((directory / "state/enrolled").exists())

    def test_proxy_error_does_not_print_unstructured_reason(self):
        with tempfile.TemporaryDirectory() as fixture:
            result = self.run_installer(Path(fixture), [200], redeem_status=502,
                                        reason="<html>untrusted-content</html>")
            self.assertNotEqual(result.returncode, 0)
            self.assertNotIn("untrusted-content", result.stderr)
            self.assertNotIn("QuietDesk enrollment reason:", result.stderr)

    def test_local_health_failure_reports_container_status(self):
        with tempfile.TemporaryDirectory() as fixture:
            directory = Path(fixture)
            result = self.run_installer(directory, [], healthy=False)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("Container status: restarting (exit code 1)", result.stderr)
            self.assertIn("docker logs --tail 50 quietdesk-enrolled-headscale", result.stderr)
            self.assertEqual((directory / "requests").read_text().splitlines(),
                             [f"{ADMIN}/node-enrollment/headscale-config"])
