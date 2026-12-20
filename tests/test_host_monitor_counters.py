import unittest
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from scripts.host_monitor_agent import network_counters, network_rates


class HostCounterTests(unittest.TestCase):
    def test_scoped_totals(self):
        self.assertEqual(network_counters({"a": (10, 20), "b": (3, 4)}, None),
                         {"rx_bytes": "13", "tx_bytes": "24", "scope": "all-non-loopback"})
        self.assertEqual(network_counters({"a": (2**64 - 1, 0)}, "a"),
                         {"rx_bytes": str(2**64 - 1), "tx_bytes": "0", "scope": "interface"})

    def test_unavailable_and_reset(self):
        self.assertIsNone(network_counters(None, None))
        self.assertIsNone(network_counters({"a": (2**64, 0)}, "a"))
        self.assertIsNone(network_rates({"a": (10, 20)}, {"a": (1, 2)}, 5))
