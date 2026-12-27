from unittest import TestCase
from unittest.mock import Mock, call, patch
from pathlib import Path
import tempfile
import json
import desktop


class DesktopTests(TestCase):
    def setUp(self):
        logs = self.enterContext(tempfile.TemporaryDirectory())
        self.enterContext(patch.object(desktop, "LOG", Path(logs)))

    def test_server_runs_natively_and_only_client_uses_wine(self):
        for action in ("start-server", "start-client"):
            cmd = desktop.command(action)
            self.assertEqual(cmd[0], "/usr/bin/sandbox-exec")
            self.assertIn(str(desktop.BASE / "loopback.sb"), cmd)
            self.assertNotIn("-gm-remote", cmd)
        server = desktop.command("start-server")
        self.assertIn(str(desktop.MAC_SERVER), server)
        self.assertFalse(any(v.startswith("WINE") for v in server))
        self.assertIn("GOMEMLIMIT=384MiB", server)
        client = desktop.command("start-client")
        self.assertIn("WINEPREFIX=" + str(desktop.BASE / "prefix-cx24"), client)
        self.assertIn("127.0.0.1", client)
        self.assertIn("60", client)
        with self.assertRaises(ValueError):
            desktop.command("delete")

    def test_native_server_readiness_and_early_failure(self):
        def start(cmd, stdout, **kwargs):
            stdout.write(b'{"event":"server_ready"}\n')
            stdout.flush()
            return child

        with tempfile.TemporaryDirectory() as tmp, patch.object(
            desktop, "LOG", Path(tmp)
        ), patch.object(desktop.subprocess, "Popen") as popen:
            child = popen.return_value
            popen.side_effect = start
            child.poll.return_value = None
            self.assertIs(desktop.control("start-server"), child)
            child.poll.return_value = 1
            with self.assertRaisesRegex(RuntimeError, "服务端"):
                desktop.control("start-server")

    def test_idle_limit_skips_transitions_and_failed_login(self):
        with tempfile.TemporaryDirectory() as tmp:
            f = Path(tmp) / "login.json"
            self.assertFalse(desktop.helper_is_idle(f))
            for stage, auth, expected in [
                ("armed", False, False),
                ("armed", True, False),
                ("lobby_prepared", True, True),
                ("lobby_prepared", False, False),
                ("login_replayed", True, True),
                ("authenticated", True, False),
                ("loading", False, False),
            ]:
                f.write_text(json.dumps({"stage": stage, "authenticated": auth}))
                self.assertEqual(desktop.helper_is_idle(f), expected)
            f.write_text("{")
            self.assertFalse(desktop.helper_is_idle(f))

    def test_only_limit_own_helper_after_authentication(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "login.json"
            for authenticated in (False, True):
                state = {"stage": "login_replayed", "authenticated": authenticated, "pid": 42}
                path.write_text(json.dumps(state))
                self.assertEqual(desktop.helper_is_idle(path, 42), authenticated)
                self.assertFalse(desktop.helper_is_idle(path, 43))

    def test_limiter_notices_success_without_waiting_a_full_watch_cycle(self):
        with patch.object(desktop, "helper_details", return_value=(None, None, 42)), patch.object(
            desktop, "helper_is_idle", return_value=False
        ), patch.object(desktop.time, "sleep", side_effect=KeyboardInterrupt) as pause:
            with self.assertRaises(KeyboardInterrupt):
                desktop.limit_idle_wait([123], 5)
            self.assertLessEqual(pause.call_args.args[0], 0.1)

    def test_only_own_client_and_servers_count(self):
        state = {
            "processes": [
                {"name": "Client.exe", "pid": 1},
                {"name": "qqt-server", "pid": 2},
            ]
        }
        self.assertEqual(desktop.pids(state, "client.exe"), [1])
        self.assertEqual(desktop.pids(state, "qqt-server"), [2])
        self.assertEqual(desktop.pids(state, "wine"), [])

    def test_duplicate_launch_leaves_existing_session_intact(self):
        with patch.object(
            desktop,
            "snapshot",
            return_value={"processes": [{"name": "Client.exe", "pid": 1}]},
        ), patch.object(desktop, "control") as ctl:
            desktop.run()
            ctl.assert_not_called()

    def test_controller_results_and_failed_start(self):
        def answer(cmd, *, stdout, **kwargs):
            status = {"server_running": True}
            data = (
                {"ok": True, "status": status}
                if "start-client" in cmd
                else {"ok": False, "message": "already stopped"}
            )
            stdout.write(json.dumps(data).encode())
            return desktop.subprocess.CompletedProcess(cmd, 0)

        with tempfile.TemporaryDirectory() as tmp, patch.object(
            desktop, "LOG", Path(tmp)
        ), patch.object(desktop.subprocess, "run", side_effect=answer):
            self.assertTrue(desktop.control("start-client")["server_running"])
            with self.assertRaisesRegex(RuntimeError, "already stopped"):
                desktop.control("stop-clients")

    def test_watch_passes_both_helpers_to_limiter(self):
        procs = [
            {"pid": i, "start": 0, "cpu_s": 0, "name": n}
            for i, n in enumerate(
                [desktop.CLIENT, desktop.SERVER, desktop.HELPER, desktop.HELPER], 1
            )
        ]
        snap = dict(
            tick=1,
            processes=procs,
            footprint_mib=620,
            pressure=1,
            fds=1490,
            cpu=26,
            disk_free_gib=160,
        )
        with patch.object(
            desktop, "snapshot", side_effect=[snap, {"processes": []}]
        ), patch.object(desktop, "limit_idle_wait") as limiter, patch.object(
            desktop.time, "sleep"
        ):
            server = Mock()
            desktop.watch(server)
            limiter.assert_called_once_with([3, 4], 5, server)

    def test_idle_helper_wait_ends_when_server_exits(self):
        server = Mock()
        server.poll.return_value = 0
        with patch.object(desktop.time, "sleep", side_effect=AssertionError):
            desktop.limit_idle_wait([], 5, server)

    def test_watch_reacts_to_resource_limits_and_missing_server(self):
        procs = [
            {"pid": i, "start": 0, "cpu_s": 0, "name": n}
            for i, n in enumerate([desktop.CLIENT, desktop.SERVER], 1)
        ]
        snap = dict(
            tick=1,
            processes=procs,
            footprint_mib=620,
            pressure=4,
            fds=1490,
            cpu=26,
            disk_free_gib=160,
        )
        server = Mock()
        server.wait.side_effect = desktop.subprocess.TimeoutExpired("qqt-server", 5)
        with patch.object(desktop, "snapshot", return_value=snap):
            with self.assertRaisesRegex(RuntimeError, "资源保护"):
                desktop.watch(server)
            self.assertEqual(server.wait.call_args_list, [call(timeout=5)] * 3)
        with patch.object(desktop, "snapshot", return_value={"processes": procs[:1]}):
            with self.assertRaisesRegex(RuntimeError, "服务端"):
                desktop.watch(server)

    def test_idle_helper_is_resumed_after_interrupt(self):
        with patch.object(desktop.psutil, "Process") as proc, patch.object(
            desktop.os.path, "samefile", return_value=True
        ), patch.object(desktop, "helper_is_idle", return_value=True), patch.object(
            desktop.time, "sleep", side_effect=KeyboardInterrupt
        ):
            helper = proc.return_value
            helper.name.return_value = desktop.HELPER
            helper.cmdline.return_value = [
                "helper",
                "-pid",
                "900",
                "-ready",
                "local-login-immediate.ready.json",
            ]
            helper.is_running.return_value = True
            with self.assertRaises(KeyboardInterrupt):
                desktop.limit_idle_wait([123], 1)
            helper.suspend.assert_called_once()
            helper.resume.assert_called_once()

    def test_controlled_stop_and_cleanup_on_exception(self):
        idle = dict(
            processes=[], footprint_mib=0, pressure=1, fds=0, cpu=0, disk_free_gib=160
        )
        active = {
            "processes": [
                {"name": desktop.CLIENT, "pid": 1},
                {"name": desktop.SERVER, "pid": 2},
            ]
        }
        with patch.object(
            desktop, "snapshot", side_effect=[idle, active, active]
        ), patch.object(desktop, "control") as ctr, patch.object(
            desktop, "watch", side_effect=KeyboardInterrupt
        ):
            with self.assertRaises(KeyboardInterrupt):
                desktop.run()
            self.assertEqual(
                [x.args[0] for x in ctr.call_args_list],
                ["start-server", "start-client", "stop-clients", "stop-server"],
            )

    def test_idle_limit_stops_as_soon_as_sso_loads(self):
        with tempfile.TemporaryDirectory() as tmp:
            f = Path(tmp) / "login.json"
            f.write_text(
                json.dumps(
                    {
                        "stage": "armed",
                        "authenticated": False,
                        "sso_module_loaded": True,
                    }
                )
            )
            self.assertFalse(desktop.helper_is_idle(f))

    def test_critical_pressure_prevents_a_new_session(self):
        with patch.object(
            desktop, "snapshot", return_value=dict(processes=[], pressure=4)
        ), patch.object(desktop, "control") as ctl:
            with self.assertRaises(RuntimeError):
                desktop.run()
            ctl.assert_not_called()

    def test_server_cleanup_even_if_native_client_did_not_respond(self):
        both = {
            "processes": [
                {"name": desktop.CLIENT, "pid": 1},
                {"name": desktop.SERVER, "pid": 2},
            ]
        }
        with patch.object(desktop, "snapshot", return_value=both), patch.object(
            desktop, "control", side_effect=[RuntimeError("test"), {}]
        ) as ctl:
            with self.assertRaises(RuntimeError):
                desktop.stop()
            self.assertEqual(
                [x.args[0] for x in ctl.call_args_list], ["stop-clients", "stop-server"]
            )

    def test_stop_option_does_not_open_a_new_game(self):
        with patch.object(desktop.sys, "argv", ["desktop.py", "stop"]), patch.object(
            desktop, "run"
        ) as run, patch.object(desktop, "stop") as stop, patch.object(
            desktop.signal, "signal"
        ), patch.object(desktop.os, "umask"):
            desktop.main()
            run.assert_not_called()
            stop.assert_called_once()

    def test_unrelated_or_expired_process_is_never_paused(self):
        with patch.object(desktop.psutil, "Process") as proc:
            proc.return_value.name.return_value = "other.exe"
            desktop.limit_idle_wait([123], 0.001)
            proc.return_value.suspend.assert_not_called()
        with patch.object(
            desktop.psutil, "Process", side_effect=desktop.psutil.NoSuchProcess(321)
        ):
            desktop.limit_idle_wait([321], 0.001)

    def test_second_helper_has_separate_identity_and_rejects_stale_file(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(
            desktop.psutil, "Process"
        ) as proc, patch.object(
            desktop.os.path, "samefile", return_value=True
        ), patch.object(
            desktop, "LOGIN_STATE", Path(tmp) / "local-login-immediate.ready.json"
        ):
            helper = proc.return_value
            helper.name.return_value = desktop.HELPER
            guest = Path(tmp) / "local-login-immediate.ready-2.json"
            helper.cmdline.return_value = [
                "helper",
                "-pid",
                "901",
                "-ready",
                "Q:\\runtime\\logs\\" + guest.name,
            ]
            guest.write_text(
                json.dumps(
                    {"pid": 900, "stage": "lobby_prepared", "authenticated": True}
                )
            )
            self.assertFalse(desktop.helper_is_idle(guest, 901))
            self.assertEqual(desktop.helper_details(123), (helper, guest, 901))
            helper.cmdline.return_value = [
                "helper",
                "-pid",
                "901",
                "-ready",
                "other.json",
            ]
            self.assertIsNone(desktop.helper_details(123))

    def test_second_client_requires_one_game_and_memory_headroom(self):
        procs = [
            {"name": desktop.CLIENT, "pid": 20},
            {"name": desktop.SERVER, "pid": 21},
        ]
        state = dict(
            processes=procs,
            footprint_mib=1240,
            pressure=2,
            fds=1520,
            cpu=60,
            disk_free_gib=180,
        )
        with tempfile.TemporaryDirectory() as tmp, patch.object(
            desktop, "LOG", Path(tmp)
        ), patch.object(desktop, "snapshot", return_value=state) as snap, patch.object(
            desktop, "control"
        ) as ctl, patch("builtins.print"):
            desktop.second_client()
            ctl.assert_called_once_with("start-client", second=True)
            ctl.reset_mock()
            for override in (
                {"processes": []},
                {"processes": procs + procs[:1]},
                {"footprint_mib": 1850},
                {"pressure": 4},
            ):
                snap.return_value = {**state, **override}
                with self.assertRaises(RuntimeError):
                    desktop.second_client()
            ctl.assert_not_called()

    def test_only_client_helper_uses_cooperative_go_scheduling(self):
        flag = "GODEBUG=asyncpreemptoff=1"
        self.assertIn(flag, desktop.command("start-client"))
        self.assertNotIn(flag, desktop.command("start-server"))

    def test_limit_parallelism_for_both_sides(self):
        flag = "GOMAXPROCS=2"
        self.assertIn(flag, desktop.command("start-client"))
        self.assertIn(flag, desktop.command("start-server"))

    def test_use_builtin_graphics(self):
        for action in ("start-client", "start-server"):
            self.assertFalse(
                any(
                    v.startswith(("WINEDLLOVERRIDES=", "VK_DRIVER_FILES=", "DXVK_"))
                    for v in desktop.command(action)
                )
            )

    def test_only_client_uses_session_clock(self):
        for ms in (
            0,
            10000000,
            2**31 - 1,
            2**31,
            28 * 86400000,
            51 * 86400000,
            80 * 86400000,
        ):
            with self.subTest(ms=ms), patch.object(
                desktop.time, "clock_gettime_ns", return_value=ms * 1000000
            ):
                for action in ("start-client", "stop-clients", "start-server"):
                    libs = [
                        v
                        for v in desktop.command(action)
                        if v.startswith("DYLD_INSERT_LIBRARIES=")
                    ]
                    self.assertEqual(
                        bool(libs), "client" in action and bool(ms & 0x80000000)
                    )
                    if libs:
                        self.assertTrue(libs[0].endswith("/wine_clock.dylib"))

    def test_native_server_can_be_managed_without_a_game_window(self):
        idle = dict(
            processes=[], footprint_mib=0, pressure=1, fds=0, cpu=0, disk_free_gib=160
        )
        active = {
            **idle,
            "processes": [{"pid": 52, "name": desktop.SERVER, "start": 5, "cpu_s": 0}],
            "tick": 1,
        }
        with patch.object(
            desktop, "snapshot", side_effect=[idle, active, idle, idle, idle]
        ), patch.object(desktop, "control") as ctl, patch.object(
            desktop.time, "sleep"
        ) as pause:
            desktop.run(server_only=True)
            ctl.assert_called_once_with("start-server")
            pause.assert_not_called()
            self.assertEqual(
                ctl.return_value.wait.call_args_list, [call(timeout=5), call(timeout=10)]
            )
