import unittest
from pathlib import Path
import product_shard_layout as shards


class ProductShardLayoutTests(unittest.TestCase):
    def test_all_layouts_preserve_whole_namespaces(self):
        source = (Path(__file__).resolve().parents[2] / 'main/config.observability.yaml.example').read_text()
        for count in (1, 2, 4, 8):
            layout = shards.layout(count)
            self.assertEqual(len({n['owner'] for n in layout}), count)
            self.assertEqual(len(shards.database_names('r255-compose-123-1', count)), count - 1)
            config = shards.inject(source, count)
            self.assertEqual(config.count('        strategy: single'), len(layout))
            self.assertIn('namespace_placement: configured', config)
            self.assertEqual(shards.override_environment('r255-compose-123-1', count).count('_MIGRATION_URL:'), count - 1)

    def test_invalid_inputs_are_rejected(self):
        with self.assertRaises(ValueError): shards.layout(3)
        with self.assertRaises(ValueError): shards.database_names('../other', 2)
        with self.assertRaises(ValueError): shards.inject('unexpected', 2)
