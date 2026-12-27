from contextlib import redirect_stdout
import io
from pathlib import Path
import subprocess
import sys
import tempfile
from unittest import TestCase
from unittest.mock import patch

import desktop
import qqt_cli as cli


def state(server=False, clients=0, pressure=1):
    names = [desktop.SERVER] * int(server) + [desktop.CLIENT] * clients
    return dict(
        processes=[{"name": name, "pid": 300 + i} for i, name in enumerate(names)],
        pressure=pressure,
        cpu=0,
        footprint_mib=130,
        fds=33,
        disk_free_gib=20,
    )


class CliTests(TestCase):
    def setUp(self):
        self.home = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.enterContext(patch.object(desktop, "LOG", self.home))
        self.snap = self.enterContext(
            patch.object(desktop, "snapshot", return_value=state())
        )
        self.control = self.enterContext(patch.object(desktop, "control"))
        self.output = self.enterContext(redirect_stdout(io.StringIO()))

    def test_server_and_start_detach_with_protection(self):
        for command, args in [("server", ["serve"]), ("start", [])]:
            with patch.object(cli, "background") as background:
                cli.run(command)
                background.assert_called_once_with(args)

    def test_client_requires_server_and_reuses_it(self):
        with patch.object(cli, "background") as background:
            with self.assertRaises(RuntimeError):
                cli.run("client")
            for command in ["client", "start"]:
                self.control.reset_mock()
                self.snap.return_value = state(True)
                cli.run(command)
                self.control.assert_called_once_with("start-client")
            background.assert_not_called()

    def test_repeat_start_and_server_do_not_duplicate(self):
        with patch.object(cli, "background") as background:
            self.snap.return_value = state(True, 1)
            for cmd in ["start", "client", "server", "status"]:
                cli.run(cmd)
            self.assertIn("300", self.output.getvalue())
            self.assertIn("301", self.output.getvalue())
            self.assertIn("18100", self.output.getvalue())
            self.control.assert_not_called()
            background.assert_not_called()

    def test_stop_and_second_use_existing_controls(self):
        with patch.object(desktop, "stop") as stop, patch.object(
            desktop, "second_client"
        ) as second:
            cli.run("second")
            cli.run("stop")
            second.assert_called_once_with()
            stop.assert_called_once_with()

    def test_unsafe_start_and_orphan_do_not_launch(self):
        with patch.object(cli, "background") as background:
            for current in [
                state(True, pressure=4),
                state(False, 1),
                state(pressure=4),
            ]:
                self.snap.return_value = current
                with self.assertRaises(RuntimeError):
                    cli.run("start")
            self.control.assert_not_called()
            background.assert_not_called()

    def test_background_reports_failed_start_and_waits_for_ready(self):
        with patch.object(cli.subprocess, "Popen") as popen:
            child = popen.return_value
            child.poll.return_value = 1
            with self.assertRaises(RuntimeError):
                cli.background(["serve"])
            child.poll.return_value = None
            self.snap.return_value = state(True)
            (self.home / "native-server.log").write_text('{"event":"server_ready"}')
            cli.background(["serve"])
            args, kw = popen.call_args
            self.assertEqual(args[0][-1], "serve")
            self.assertTrue(kw["start_new_session"])
            self.assertEqual(kw["stdin"], subprocess.DEVNULL)
            self.assertNotEqual(kw["stdout"], subprocess.PIPE)

    def test_start_waits_for_client_and_helper_then_releases_terminal(self):
        created = state(True, 1)
        ready = state(True, 1)
        ready["processes"].append({"name": desktop.HELPER, "pid": 302})
        self.snap.side_effect = [state(True), created, ready]
        with patch.object(cli.subprocess, "Popen") as popen, patch.object(
            cli.time, "sleep"
        ) as pause:
            popen.return_value.poll.return_value = None
            cli.background([])
            self.assertEqual(pause.call_count, 2)
            self.assertTrue(popen.call_args.args[0][-1].endswith("desktop.py"))
            popen.return_value.terminate.assert_not_called()

    def test_start_timeout_only_signals_new_launcher(self):
        with patch.object(cli.subprocess, "Popen") as popen, patch.object(
            cli.time, "monotonic", side_effect=[10, 110]
        ):
            with self.assertRaisesRegex(RuntimeError, "超时"):
                cli.background([])
            popen.return_value.terminate.assert_called_once_with()
            self.control.assert_not_called()

    def test_stop_waits_for_the_previous_guard(self):
        with patch.object(
            cli.fcntl, "flock", side_effect=[BlockingIOError, None]
        ), patch.object(cli.time, "sleep") as pause:
            cli.wait_until_stopped()
            pause.assert_called_once()
        with patch.object(
            cli.fcntl, "flock", side_effect=BlockingIOError
        ), patch.object(cli.time, "monotonic", side_effect=[0, 20]):
            with self.assertRaisesRegex(RuntimeError, "清理"):
                cli.wait_until_stopped()

    def test_shell_help_invalid_input_and_symlink(self):
        root = self.home / "mock installation"
        (root / ".venv/bin").mkdir(parents=True)
        (root / ".venv/bin/python3").symlink_to(sys.executable)
        script = root / "qqt.sh"
        script.write_bytes(Path(__file__).with_name("qqt.sh").read_bytes())
        script.chmod(0o700)
        (root / "qqt_cli.py").write_text("import sys\nprint(sys.argv[1:])\n")
        cmd = self.home / "qqt"
        cmd.symlink_to(script)

        def invoke(*args):
            return subprocess.run(
                [cmd, *args], cwd="/", capture_output=True, text=True, timeout=5
            )

        for args in [(), ("help",), ("--help",)]:
            answer = invoke(*args)
            self.assertEqual(answer.returncode, 0)
            self.assertIn("status", answer.stdout)
        for args in [("strat",), ("stop", "unknown"), ("start", "-x")]:
            self.assertEqual(invoke(*args).returncode, 2)
        for command in ["start", "server", "client", "stop", "second", "status"]:
            self.assertEqual(invoke(command).stdout.strip(), repr([command]))
