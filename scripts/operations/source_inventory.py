#!/usr/bin/env python3
"""Validate source files recorded in an immutable runtime build receipt."""
import hashlib
from pathlib import Path, PurePosixPath


def source_file(root, name):
    path = PurePosixPath(name)
    if path.is_absolute() or '..' in path.parts or '.git' in path.parts:
        raise ValueError('unsafe source path')
    if path.name.startswith('.env') and name != '.env.example':
        raise ValueError('secret configuration is not a source input')
    file = root / name
    if not file.resolve().is_relative_to(root.resolve()) or file.is_symlink() or not file.is_file():
        raise ValueError('source escaped repository')
    return file


def checked_source(root, name, expected):
    file = source_file(root, name)
    if hashlib.sha256(file.read_bytes()).hexdigest() != expected:
        raise ValueError('source differs from checked build: ' + name)


def backend_inventory(root):
    # Release builds stream an explicit tar context; Docker does not apply
    # .dockerignore to that input form. Bind all compiled backend inputs.
    return {'Dockerfile', 'go.mod', 'go.sum', 'main.go', 'ru.json'} | {
        str(path.relative_to(root)) for path in (root / 'internal').rglob('*')
        if path.is_file() and path.suffix in ['.go', '.sql', '.js']
        and not path.name.endswith('_test.go')
    }
