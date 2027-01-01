import collections
import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location("product_capacity", Path(__file__).with_name("product_capacity.py"))
capacity = importlib.util.module_from_spec(spec)
spec.loader.exec_module(capacity)


class ProductCapacityTests(unittest.TestCase):
    def test_schedule_is_reproducible_and_matches_each_complete_mix(self):
        offered = capacity.schedule(300, 42)
        self.assertEqual(offered, capacity.schedule(300, 42))
        for start in range(0, 300, 100):
            self.assertEqual(collections.Counter(offered[start:start + 100]), capacity.MIX)

    def test_dropped_and_failed_requests_are_counted(self):
        result = capacity.summarize([("public", 10, True), ("public", 90, False),
                                     ("admin", None, False)], ["public", "public", "admin"], 2)
        self.assertEqual(result["total"]["errors"], 2)
        self.assertEqual(result["operations"]["public"]["p99_ms"], 90)
        self.assertIsNone(result["operations"]["admin"]["p95_ms"])
        self.assertEqual(result["total"]["successful_rps"], .5)

    def test_endpoints_are_restricted_before_network_access(self):
        for base, path in (("http://example.org", "/"), (capacity.ADMIN, "//example.org"),
                           (capacity.PUBLIC, "https://example.org"), (capacity.ADMIN, "/x#fragment")):
            with self.assertRaises(ValueError):
                capacity.request(None, base, path)

    def test_identifier_rejects_noncanonical_values(self):
        with self.assertRaises(ValueError):
            capacity.identifier("123")
        self.assertEqual(capacity.identifier("00000000-0000-0000-0000-000000000001"),
                         "00000000-0000-0000-0000-000000000001")


if __name__ == "__main__":
    unittest.main()
