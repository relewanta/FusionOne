#!/usr/bin/env python3
"""Validate rendered Compose budgets without printing config/secrets or deploying."""
import argparse
from decimal import Decimal
import ipaddress
import json
import re
import sys


def validate(model, host_memory, host_cpus, host_reserve, disk_free, disk_reserve):
    def require(condition, reason):
        if not condition:
            raise ValueError(reason)

    def positive(value):
        n = int(str(value))
        require(n > 0, 'resource limit must be positive')
        return n

    def bytes_size(value):
        match = re.fullmatch(r'([1-9][0-9]*)([kmg])', str(value), re.I)
        require(match is not None, 'explicit finite log size required')
        return int(match[1]) * 1024 ** ('kmg'.index(match[2].lower()) + 1)

    require(host_memory > 0 and host_cpus.is_finite() and host_cpus > 0 and host_reserve > 0,
            'explicit host capacity/reserve required')
    require(disk_reserve >= 3 * 1024**3 and disk_free > disk_reserve, 'insufficient disk reserve')
    services = model['services']
    require(set(services) == {'bot', 'frontend', 'db', 'redis', 'uploads-init'}, 'service inventory mismatch')
    total_memory, log_target = 0, 0
    for name, service in services.items():
        memory = positive(service['mem_limit'])
        require(positive(service['memswap_limit']) == memory, 'swap allowance must not exceed RAM budget')
        cpu = Decimal(str(service['cpus']))
        require(cpu.is_finite() and 0 < cpu <= host_cpus, 'invalid service CPU budget')
        positive(service['pids_limit'])
        total_memory += memory
        logging = service['logging']
        require(logging['driver'] == 'json-file', 'bounded Docker logging required')
        log_target += bytes_size(logging['options']['max-size']) * positive(logging['options']['max-file'])
        for port in service.get('ports', []):
            require(name == 'frontend' and ipaddress.ip_address(port['host_ip']).is_loopback,
                    'only loopback frontend ingress may publish a port')
    require(total_memory + host_reserve <= host_memory, 'container RAM exceeds host budget/reserve')
    require(log_target < disk_free - disk_reserve, 'log targets consume disk reserve')
    frontend = services['frontend']['networks']['default']['ipv4_address']
    require(services['bot']['environment']['TRUSTED_PROXY_CIDRS'] == frontend + '/32',
            'backend must trust only the declared frontend proxy')
    def option(command, name):
        require(command.count(name) == 1, 'missing/duplicate Redis queue option')
        return command[command.index(name) + 1]
    redis = services['redis']
    require(option(redis['command'], '--maxmemory-policy') == 'noeviction' and
            option(redis['command'], '--appendonly') == 'yes' and
            option(redis['command'], '--appendfsync') == 'always', 'unsafe Redis queue policy')
    require(positive(option(redis['command'], '--maxmemory')) < positive(redis['mem_limit']),
            'Redis requires measured memory headroom')
    def pg_setting(key):
        values = [s.split('=', 1)[1] for s in services['db']['command'] if s.startswith(key + '=')]
        require(len(values) == 1, 'missing/duplicate PostgreSQL capacity setting')
        return int(values[0])
    pool = services['bot']['environment']
    opened = positive(pool['DB_MAX_OPEN_CONNS'])
    idle = int(pool['DB_MAX_IDLE_CONNS'])
    reserve = positive(pool['DB_OPERATIONAL_RESERVE'])
    reserved = pg_setting('superuser_reserved_connections')
    role_reserved = [s.split('=', 1)[1] for s in services['db']['command'] if s.startswith('reserved_connections=')]
    require(len(role_reserved) <= 1, 'duplicate reserved-role setting')
    reserved_role_slots = int(role_reserved[0]) if role_reserved else 0
    require(opened >= 2 and 0 <= idle <= opened and reserved >= 0 and reserved_role_slots >= 0 and
            opened + reserve <= pg_setting('max_connections') - reserved - reserved_role_slots,
            'database pool consumes operational/server reserve')
    return dict(status='PASS', container_memory_bytes=total_memory, host_reserve_bytes=host_reserve,
                docker_log_rotation_target_bytes=log_target, deployment='UNRUN', production_ready=False)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ['host-memory', 'host-reserve', 'disk-free', 'disk-reserve']:
        parser.add_argument('--' + name + '-bytes', required=True, type=int)
    parser.add_argument('--host-cpus', required=True, type=Decimal)
    args = parser.parse_args()
    try:
        result = validate(json.load(sys.stdin), args.host_memory_bytes, args.host_cpus,
                          args.host_reserve_bytes, args.disk_free_bytes, args.disk_reserve_bytes)
    except (ValueError, KeyError, TypeError, IndexError, ArithmeticError):
        print(json.dumps(dict(status='FAIL', reason='invalid or incomplete runtime budget profile', deployment='UNRUN')))
        raise SystemExit(1)
    print(json.dumps(result))
