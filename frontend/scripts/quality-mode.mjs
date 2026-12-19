import { mkdir, writeFile } from 'node:fs/promises'
import { spawnSync } from 'node:child_process'
import path from 'node:path'

const root = process.cwd()
const [mode, ...arguments_] = process.argv.slice(2)
const options = { files: [], unit: [] }

for (let index = 0; index < arguments_.length; index += 1) {
  const argument = arguments_[index]
  const [key, inlineValue] = argument.replace(/^--/, '').split(/=(.*)/s, 2)
  if (key !== 'file' && key !== 'unit')
    throw new Error(`Unknown option: ${argument}`)
  const value = inlineValue ?? arguments_[++index]
  if (!value) throw new Error(`Missing value for --${key}`)
  options[key === 'file' ? 'files' : 'unit'].push(value)
}

if (!['fast', 'standard', 'full'].includes(mode)) {
  throw new Error('Usage: npm run qa:<fast|standard|full> -- [options]')
}
if (mode === 'fast' && options.files.length === 0) {
  throw new Error('FAST needs at least one --file path.')
}
if (mode !== 'fast' && options.files.length) {
  throw new Error(`--file is only supported in FAST mode.`)
}

const logDirectory = path.join(root, '.quality-artifacts/logs')
await mkdir(logDirectory, { recursive: true })
const logPath = path.join(
  logDirectory,
  `qa-${mode}-${new Date().toISOString().replaceAll(/[:.]/g, '-')}.log`,
)
const logParts = []
const failures = []

function displayTail(output, maxLines = 12) {
  return output.trimEnd().split('\n').slice(-maxLines).join('\n')
}

function run(label, command, args) {
  process.stdout.write(`[${mode}] ${label} …\n`)
  const result = spawnSync(command, args, {
    cwd: root,
    encoding: 'utf8',
    maxBuffer: 32 * 1024 * 1024,
    env: process.env,
  })
  const output = `${result.stdout ?? ''}${result.stderr ?? ''}`
  logParts.push(`\n$ ${command} ${args.join(' ')}\n${output}`)
  let failed = false
  if (result.error) {
    failures.push(`${label}: ${result.error.message}`)
    failed = true
  } else if (result.status !== 0) {
    failures.push(`${label}: exit ${result.status}`)
    failed = true
  }
  if (output.trim()) process.stdout.write(`${displayTail(output)}\n`)
  if (failed)
    process.stdout.write(`[${mode}] ${label} failed; details: ${logPath}\n`)
  return !failed
}

function npmRun(script) {
  return run(script, 'npm', ['run', script])
}

function validatePath(file) {
  const resolved = path.resolve(root, file)
  if (!resolved.startsWith(`${root}${path.sep}`)) {
    throw new Error(`Path must stay within frontend/: ${file}`)
  }
  return path.relative(root, resolved)
}

function runUnitTests(files = []) {
  const unitFiles = files.map(validatePath)
  const nodeUnitFiles = unitFiles.filter((file) =>
    file.startsWith('tests/unit/'),
  )
  const vitestFiles = unitFiles.filter((file) =>
    file.startsWith('tests/vitest/'),
  )
  if (nodeUnitFiles.length + vitestFiles.length !== unitFiles.length) {
    throw new Error('--unit paths must be under tests/unit/ or tests/vitest/.')
  }
  if (nodeUnitFiles.length) {
    run('targeted Node unit tests', process.execPath, [
      '--experimental-vm-modules',
      '--test',
      ...nodeUnitFiles,
    ])
  }
  if (vitestFiles.length) {
    run('targeted Vitest tests', process.execPath, [
      'node_modules/vitest/vitest.mjs',
      'run',
      ...vitestFiles,
    ])
  }
}

try {
  if (mode === 'fast') {
    for (const file of options.files.map(validatePath)) {
      run('targeted ESLint', process.execPath, [
        'node_modules/eslint/bin/eslint.js',
        file,
      ])
      run('targeted Prettier', process.execPath, [
        'node_modules/prettier/bin/prettier.cjs',
        '--check',
        file,
      ])
    }
    runUnitTests(options.unit)
  } else if (mode === 'standard') {
    npmRun('lint')
    npmRun('format:check')
    if (options.unit.length) runUnitTests(options.unit)
    else process.stdout.write('[standard] no related unit tests selected\n')
  } else {
    for (const gate of [
      'lint',
      'format:check',
      'test:unit',
      'test:vitest',
      'build',
      'test:pwa',
    ]) {
      npmRun(gate)
    }
  }
} finally {
  await writeFile(logPath, logParts.join('\n'), 'utf8')
}

if (failures.length) {
  throw new Error(
    `${failures.length} QA gate(s) failed (${failures.join('; ')}); details: ${logPath}`,
  )
}
process.stdout.write(
  `QA ${mode.toUpperCase()} automated checks passed. Log: ${logPath}\n`,
)
