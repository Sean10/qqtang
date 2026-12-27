from unittest import TestCase
from resources import alert_reason, snapshot


class ResourceTests(TestCase):
    def test_idle_uses_existing_game_engine_only(self):
        snap = snapshot({})
        self.assertIn("swap_mib", snap)
        self.assertIn(snap["pressure"], (1, 2, 4))
        if not any("qqt-server" in item["name"] for item in snap["processes"]):
            self.skipTest("实时进程检查需要已启动的本机服务端")
        self.assertGreater(snap["footprint_mib"], 0)
        self.assertTrue(
            all(item["pid"] > 0 and item["threads"] > 0 for item in snap["processes"])
        )

    def test_warning_alone_is_reported_without_forcing_exit(self):
        self.assertIsNone(
            alert_reason(
                dict(pressure=2, footprint_mib=480, fds=1000, cpu=8, disk_free_gib=160)
            )
        )

    def test_guard_detects_dangerous_growth(self):
        baseline = dict(
            pressure=1, footprint_mib=480, fds=1000, cpu=8, disk_free_gib=160
        )
        for key, value in [
            ("pressure", 4),
            ("footprint_mib", 2600),
            ("fds", 5200),
            ("cpu", 280),
            ("disk_free_gib", 4),
        ]:
            self.assertTrue(alert_reason({**baseline, key: value}))

    def test_two_danger_samples_trigger_only_the_game_guard(self):
        from unittest.mock import patch
        import resources

        state = dict(
            processes=[],
            tick=0,
            pressure=4,
            footprint_mib=600,
            fds=2000,
            cpu=25,
            disk_free_gib=100,
        )
        with patch.object(resources, "snapshot", return_value=state), patch.object(
            resources.time, "sleep"
        ) as sleep, patch.object(resources, "stop_game") as stop, patch(
            "builtins.print"
        ):
            self.assertEqual(resources.record(1), 2)
            stop.assert_called_once()
            sleep.assert_called_once()

    def test_grace_period_clears_after_recovery(self):
        from unittest.mock import patch
        import resources

        valid = dict(
            processes=[],
            tick=62,
            pressure=1,
            footprint_mib=600,
            fds=2000,
            cpu=25,
            disk_free_gib=100,
        )
        warn = {**valid, "pressure": 4}
        with patch.object(
            resources, "snapshot", side_effect=[warn, valid, warn]
        ), patch.object(
            resources.time, "monotonic", side_effect=[0, 0, 61, 62, 3602]
        ), patch.object(resources.time, "sleep"), patch.object(
            resources, "stop_game"
        ) as stop, patch("builtins.print"):
            self.assertEqual(resources.record(1), 0)
            stop.assert_not_called()

    def test_native_shutdown_never_targets_unrelated_processes(self):
        from unittest.mock import Mock, patch
        import resources

        def process(path):
            stub = Mock()
            stub.info = {"name": path.name}
            stub.exe.return_value = str(path)
            stub.is_running.return_value = False
            return stub

        native = process(resources.MAC_SERVER)
        other = process(resources.BASE / "other" / resources.MAC_SERVER.name)
        with patch.object(
            resources.psutil, "process_iter", return_value=[native, other]
        ):
            resources.stop_native()
        native.terminate.assert_called_once()
        native.wait.assert_not_called()
        other.terminate.assert_not_called()

    def test_guard_closes_native_service_even_if_wine_not_responding(self):
        from unittest.mock import patch
        import resources

        with patch.object(
            resources.subprocess, "run", side_effect=OSError("test")
        ) as close, patch.object(resources, "stop_native") as native:
            with self.assertRaises(OSError):
                resources.stop_game()
            native.assert_called_once()
            self.assertEqual(
                close.call_args.kwargs["env"]["WINEPREFIX"],
                str(resources.BASE / "prefix-cx24"),
            )

    def test_external_stop_returns_once_child_awaits_parent_reaping(self):
        from unittest.mock import Mock, patch
        import resources

        native = Mock(info={"name": resources.MAC_SERVER.name})
        native.exe.return_value = str(resources.MAC_SERVER)
        native.is_running.return_value = True
        native.status.return_value = resources.psutil.STATUS_ZOMBIE
        native.wait.side_effect = AssertionError(
            "would deadlock against the parent's stop lock"
        )
        with patch.object(resources.psutil, "process_iter", return_value=[native]):
            resources.stop_native()
        native.terminate.assert_called_once()
        native.wait.assert_not_called()

    def test_stalled_server_leaves_explicit_failure(self):
        from unittest.mock import Mock, patch
        import resources

        native = Mock(info={"name": resources.MAC_SERVER.name})
        native.exe.return_value = str(resources.MAC_SERVER)
        native.is_running.return_value = True
        native.status.return_value = resources.psutil.STATUS_RUNNING
        with patch.object(
            resources.psutil, "process_iter", return_value=[native]
        ), patch.object(resources.time, "monotonic", side_effect=[1, 12]):
            with self.assertRaises(RuntimeError):
                resources.stop_native()
