"""Explicit, disposable product benchmark layouts. No production config defaults."""
import json
from pathlib import Path
import re

INVENTORY = Path(__file__).with_name('shard-namespaces.json')
GROUPS = ('qa_monitor', 'qa_shards', 'qa_balance', 'qa_resources', 'qa_coordinator', 'qa_audit')


def owners(count):
    if count not in (1, 2, 4, 8):
        raise ValueError('shard count must be 1, 2, 4 or 8')
    return ['system'] + [f'shard-{i}' for i in range(1, count)]


def database_names(run, count):
    if not re.fullmatch(r'r255-compose-[0-9]+-[0-9]+', run):
        raise ValueError('invalid QA run')
    return [f"zubrium_qa_{run.replace('-', '_')}_s{i}" for i in range(1, len(owners(count)))]


def layout(count):
    shards = owners(count)
    inventory = json.loads(INVENTORY.read_text())
    if not inventory or len({(n['module'], n['namespace']) for n in inventory}) != len(inventory):
        raise ValueError('invalid namespace inventory')
    return [{'module': n['module'], 'namespace': n['namespace'], 'owner': 'system' if n['module'] == 'configuration' else shards[i % count]}
            for i, n in enumerate(inventory)]


def inject(source, count):
    shards = owners(count)
    if source.count('  namespace_placement: single\n') != 1 or source.count('  access_groups:\n') != 1 or '\n  sharding:\n' in source:
        raise ValueError('unexpected Core config structure')
    lines = ['  sharding:', '    system_id: system', '    max_journal_change_bytes: 16777216',
             '    access: {monitoring: qa_monitor, shards: qa_shards, balancing: qa_balance, resources: qa_resources, coordinator: qa_coordinator, audit: qa_audit}',
             '    worker: {concurrency: 1, page_rows: 100, page_bytes: 33554432, steps_per_task: 10, lease_duration: 1m, task_timeout: 1m, poll_interval: 1s}']
    if count == 1:
        lines.append('    shards: []')
    else:
        lines.append('    shards:')
        for i, shard in enumerate(shards[1:], 1):
            lines += [f'      - id: {shard}', f'        database_url_env: ZUBRIUM_QA_SHARD_{i}_URL',
                      f'        migration_database_url_env: ZUBRIUM_QA_SHARD_{i}_MIGRATION_URL']
    lines.append('    assignments:')
    for item in layout(count):
        lines += [f"      - module: {json.dumps(item['module'])}", f"        namespace: {json.dumps(item['namespace'])}",
                  '        strategy: single', '        partitions: 1', '        stripes: 0',
                  '        initialize: true', f"        initial_owners: [{item['owner']}]"]
    source = source.replace('  namespace_placement: single\n', '  namespace_placement: configured\n', 1)
    return source.replace('  access_groups:\n', '\n'.join(lines) + '\n  access_groups:\n' +
                          ''.join(f'    {group}: 2\n' for group in GROUPS), 1)


def override_environment(run, count):
    result = []
    for i, database in enumerate(database_names(run, count), 1):
        result += [f'      ZUBRIUM_QA_SHARD_{i}_URL: "postgres://obs_runtime:${{OBS_POSTGRES_RUNTIME_PASSWORD}}@obs-postgres:5432/{database}?sslmode=disable"',
                   f'      ZUBRIUM_QA_SHARD_{i}_MIGRATION_URL: "postgres://obs_migrator:${{OBS_POSTGRES_MIGRATION_PASSWORD}}@obs-postgres:5432/{database}?sslmode=disable"']
    return '\n'.join(result) + ('\n' if result else '')
