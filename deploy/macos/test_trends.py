from unittest import TestCase
from datetime import datetime, timezone
from trends import summarize, extract


def sample(t, pid=1, memory=600, pressure=1):
    return dict(
        timestamp=datetime.fromtimestamp(t, timezone.utc).isoformat(),
        tick=t,
        footprint_mib=memory,
        rss_mib=416,
        pressure=pressure,
        threads=155,
        fds=1200,
        runtime_mib=0.5,
        swap_mib=25000,
        cpu=21,
        alert=None,
        processes=[
            dict(pid=pid, start=5, name="Client.exe", footprint_mib=memory - 450),
            dict(pid=4, start=6, name="qqt-server-local.exe", footprint_mib=140),
        ],
    )


class TrendTests(TestCase):
    def test_guest_enters_then_exits_during_one_primary_session(self):
        middle = sample(15, memory=1330)
        guest = dict(pid=2, start=10, name="Client.exe", footprint_mib=730)
        middle["processes"][0]["footprint_mib"] = 150
        middle["processes"].insert(0, guest)
        rows = [extract(sample(0)), extract(middle), extract(sample(30))]
        report = summarize(rows)
        self.assertTrue(report["continuous"])
        self.assertEqual(report["dual_samples"], 1)
        self.assertEqual(report["metrics"]["client_mib"]["peak"], 880)
        self.assertEqual(report["metrics"]["primary_mib"]["peak"], 150)
        self.assertEqual(report["metrics"]["guest_mib"]["peak"], 730)
        self.assertFalse(
            summarize(rows[:2] + [extract(sample(30, pid=2))])["continuous"]
        )

    def test_does_not_hide_system_sleep_or_clock_changes(self):
        rows = [extract(sample(t)) for t in (0, 15)]
        rows[0]["timestamp"] = "2026-12-27T13:00:00+08:00"
        rows[1]["timestamp"] = "2026-12-27T14:00:15+08:00"
        report = summarize(rows)
        self.assertEqual(report["max_wall_gap_s"], 3615)
        self.assertFalse(report["continuous"])

    def test_native_server_is_included_in_memory_and_identity(self):
        data = sample(15)
        data["processes"][1]["name"] = "qqt-server"
        row = extract(data)
        self.assertFalse(row["missing"])
        self.assertEqual(row["server_mib"], 140)

    def test_four_hours_of_same_session(self):
        rows = [extract(sample(t)) for t in range(0, 14401, 15)]
        report = summarize(rows)
        self.assertEqual(report["duration_s"], 14400)
        self.assertTrue(report["continuous"])
        self.assertEqual(report["metrics"]["client_mib"]["change"], 0)

    def test_restarts_gaps_and_alerts_are_not_hidden(self):
        rows = [extract(sample(t)) for t in range(0, 14401, 15)]
        rows[500] = extract(sample(7500, pid=11))
        rows[600] = extract(sample(9000, pressure=4))
        del rows[300:304]
        self.assertFalse(summarize(rows)["continuous"])
        self.assertGreater(summarize(rows)["max_gap_s"], 60)
        self.assertEqual(summarize(rows)["critical_samples"], 1)

    def test_warmup_and_growth_are_visible_separately(self):
        rows = [extract(sample(t, memory=600 + t / 60)) for t in range(0, 14401, 15)]
        report = summarize(rows)
        self.assertGreater(report["metrics"]["client_mib"]["change"], 200)
        self.assertEqual(report["metrics"]["server_mib"]["change"], 0)

    def test_missing_client_never_counts_as_runtime(self):
        data = sample(15)
        rows = [extract({**data, "processes": data["processes"][1:]})]
        self.assertFalse(summarize(rows)["continuous"])
        self.assertEqual(summarize(rows)["missing_samples"], 1)
