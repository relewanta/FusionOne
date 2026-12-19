#!/usr/bin/env python3
"""Run the existing current-schema regression manifest; require every receipt."""
import argparse
import json
from pathlib import Path
import re
import subprocess

ROOT = Path(__file__).resolve().parents[2]
MANIFEST = ROOT / 'scripts/acceptance/r1-regression-cases.json'
TEST_TIMEOUT = '10m'


def regression_cases():
    groups = json.loads(MANIFEST.read_text())['groups']
    return [row for group in groups.values() for row in group]


def required_tests():
    names = [case['test'] for case in regression_cases()]
    if not names or len(names) != len(set(names)):
        raise ValueError('empty or duplicate regression selection')
    return names


def verify(raw, names):
    events = [json.loads(line) for line in raw.splitlines() if line.strip()]
    if any(e.get('Action') in ('fail', 'skip') for e in events):
        raise ValueError('failed or skipped regression')
    passed = {e.get('Test') for e in events if e.get('Action') == 'pass'}
    missing = set(names) - passed
    if missing:
        raise ValueError('missing regression receipts: ' + ','.join(sorted(missing)))
    return {'status': 'PASS', 'required': len(names), 'skips': 0}


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    names = required_tests()
    packages = sorted({'./' + str(Path(case['source']).parent) for case in regression_cases()})
    pattern = '^(' + '|'.join(re.escape(n) for n in names) + ')$'
    with args.output.open('wb') as stream:
        # This serial manifest creates and drops many disposable PostgreSQL databases.
        # Keep the package-level timeout above slow but healthy constrained runners.
        subprocess.run(['go', 'test', '-race', '-count=1', f'-timeout={TEST_TIMEOUT}', '-json',
                        '-run=' + pattern, *packages],
                       cwd=ROOT, stdout=stream, check=True)
    print(json.dumps(verify(args.output.read_text(), names)))
