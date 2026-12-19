export function registrySummary(value, owner) {
  if (
    value?.schema_version !== 1 ||
    value.owner_ref !== owner ||
    !Number.isSafeInteger(value.limit) ||
    value.limit < 0 ||
    !Array.isArray(value.devices)
  )
    throw new Error('invalid_device_registry')
  const ids = new Set(),
    registered = []
  for (const device of value.devices) {
    if (
      typeof device.id !== 'string' ||
      ids.has(device.id) ||
      !Number.isSafeInteger(device.revision) ||
      device.revision <= 0 ||
      !Number.isSafeInteger(device.retention_rank) ||
      device.retention_rank < 0 ||
      !Number.isFinite(Date.parse(device.registered_at))
    )
      throw new Error('invalid_device_registry')
    ids.add(device.id)
    if (device.state === 'registered') registered.push(device)
  }
  if (registered.length !== value.used) throw new Error('invalid_device_count')
  if (
    value.next_at &&
    (!Number.isFinite(Date.parse(value.next_at)) ||
      !Number.isSafeInteger(value.next_limit) ||
      value.next_limit < 0)
  )
    throw new Error('invalid_next_cap')
  return { ...value, registered }
}
export function unbindRequest(device, command) {
  if (
    !device?.id ||
    !Number.isSafeInteger(device.revision) ||
    device.revision <= 0 ||
    !/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(command)
  )
    throw new Error('invalid_device_selection')
  return { command_id: command, expected_revision: device.revision }
}
