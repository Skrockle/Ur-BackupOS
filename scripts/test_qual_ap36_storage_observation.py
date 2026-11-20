"""Offline negative controls for the AP36 observation projection."""
import runpy
from pathlib import Path
import unittest

P = Path(__file__).with_name("qual-ap36-storage-observation.py")


class ObservationTest(unittest.TestCase):
    def test_fresh_single_set_and_negative_controls(self):
        project = runpy.run_path(str(P))["project"]
        drives = [dict(disk_index=i, pool_index=0, set_index=0,
                       endpoint=f"/mnt/ubos-ap36-clean/s{i}", runtimeState="online",
                       capacityObservationSource="live_probe", capacityObservationAgeSeconds=0,
                       totalspace=1000, availspace=700+i) for i in range(8)]
        info = dict(backend=dict(standardSCParity=2, totalDrivesPerSet=[8]), servers=[dict(drives=drives)])
        row = project(info, {6, 7}, "2026-11-20T22:20:00Z")
        self.assertEqual(row["capacity"], dict(total_bytes=6000, free_bytes=4215))
        self.assertEqual([d["slot"] for d in row["devices"] if d["replacement"]], [7, 8])
        self.assertNotIn("heal", row)
        drives[0]["capacityObservationSource"] = "stale"
        self.assertNotIn("capacity", project(info, {6, 7}, "2026-11-20T22:20:00Z"))
        drives[0]["runtimeState"] = "offline"
        self.assertEqual(project(info, {6, 7}, "2026-11-20T22:20:00Z")["devices"][0]["state"], "missing")
        drives[0]["disk_index"] = 1
        with self.assertRaises(ValueError):
            project(info, {6, 7}, "2026-11-20T22:20:00Z")


if __name__ == "__main__":
    unittest.main()
