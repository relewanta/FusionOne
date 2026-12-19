#!/usr/bin/env python3
"""Independent Panel/node backup inventory contract; never external acceptance."""
import datetime as dt
import json
from pathlib import Path, PurePosixPath
import re

import fusion_backup as backup

FORMAT = 'remnawave-independent-backup-inventory-v1'


def require(ok, message):
    if not ok:
        raise backup.Failure(message)


def validate(value, *, fusion_instance, now):
    require(isinstance(value, dict) and set(value) == {'format', 'instance_id', 'snapshot_at_utc', 'artifacts', 'nodes'}, 'Exact independent Remnawave inventory required.')
    require(value['format'] == FORMAT and isinstance(value['instance_id'], str) and re.fullmatch(r'[A-Za-z0-9_-]{1,128}', value['instance_id']) and value['instance_id'] != fusion_instance, 'Independent Remnawave instance identity required.')
    try:
        timestamp = dt.datetime.fromisoformat(value['snapshot_at_utc'].replace('Z', '+00:00'))
        require(timestamp.utcoffset() == dt.timedelta(0) and 0 < timestamp.timestamp() <= now, 'Invalid independent snapshot clock.')
    except (ValueError, TypeError, AttributeError):
        raise backup.Failure('Explicit UTC independent snapshot timestamp required.') from None
    artifacts = value['artifacts']
    require(isinstance(artifacts, list) and artifacts, 'Independent encrypted artifact references required.')
    names, kinds = set(), set()
    for item in artifacts:
        require(isinstance(item, dict) and set(item) == {'id', 'kind', 'encrypted_reference', 'sha256', 'encryption'}, 'Exact independent artifact metadata required.')
        require(isinstance(item['id'], str) and re.fullmatch(r'[A-Za-z0-9_-]{1,128}', item['id']) and item['id'] not in names, 'Unique independent artifact ID required.')
        require(item['kind'] in {'database', 'configuration', 'required-secrets', 'node-configuration'}, 'Unsupported inventory artifact kind.')
        require(isinstance(item['encrypted_reference'], str) and 0 < len(item['encrypted_reference']) <= 2048 and not any(c in item['encrypted_reference'] for c in ('\0', '\n', '\r')), 'Explicit opaque encrypted artifact reference required.')
        require(isinstance(item['sha256'], str) and re.fullmatch(r'[a-f0-9]{64}', item['sha256']) and isinstance(item['encryption'], str) and 0 < len(item['encryption']) <= 128, 'Encryption description and artifact checksum required.')
        names.add(item['id']);kinds.add(item['kind'])
    require({'database', 'configuration', 'required-secrets', 'node-configuration'} <= kinds, 'Panel DB/config/needed secrets and node config are separate required scope.')
    require(isinstance(value['nodes'], list) and value['nodes'], 'Explicit reproducible node inventory required.')
    nodes = set()
    node_artifacts = {item['id'] for item in artifacts if item['kind'] == 'node-configuration'}
    for item in value['nodes']:
        require(isinstance(item, dict) and set(item) == {'id', 'software_version', 'configuration_artifact'}, 'Exact node reproduction metadata required.')
        require(isinstance(item['id'], str) and re.fullmatch(r'[A-Za-z0-9_-]{1,128}', item['id']) and item['id'] not in nodes and isinstance(item['software_version'], str) and 0 < len(item['software_version']) <= 128 and item['configuration_artifact'] in node_artifacts, 'Node version/config reference required.')
        nodes.add(item['id'])
    # Shape/checksum metadata is no proof of byte custody, encryption, freshness
    # policy, restore viability or external durability. These remain full A/G12.
    return dict(status='LOCAL_CONTRACT_VERIFIED', instance_id=value['instance_id'], snapshot_at_utc=value['snapshot_at_utc'], artifact_count=len(artifacts), node_count=len(nodes), external_proof='UNVERIFIED', reconciliation_required=True)


def check_local_artifacts(root, value):
    """Opt-in integrity-only drill on explicitly owned local encrypted fixtures."""
    root = Path(root).resolve()
    for item in value['artifacts']:
        reference = PurePosixPath(item['encrypted_reference'])
        require(not reference.is_absolute() and '..' not in reference.parts and reference.as_posix() == item['encrypted_reference'], 'Owned local artifact path required.')
        file = root / reference
        require(file.resolve().is_relative_to(root) and not file.is_symlink() and file.is_file(), 'Local artifact escaped the owned drill root.')
        require(backup.digest(file) == item['sha256'], 'Independent artifact checksum mismatch.')
    return dict(status='LOCAL_FILE_INTEGRITY_VERIFIED', external_proof='UNVERIFIED')
