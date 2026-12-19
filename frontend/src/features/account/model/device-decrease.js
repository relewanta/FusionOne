// All fields are selection/preconditions. Dates, ownership and entitlement
// authority are recomputed by the server; current paid rights are never edited.
export function deviceDecreaseRequest(view, target, kept, commandID) {
  if (
    !view?.can_schedule ||
    !Number.isSafeInteger(target) ||
    target < 3 ||
    target >= view.current_limit ||
    (view.fixed_target_limit && view.fixed_target_limit !== target)
  )
    throw new Error('selection_invalid')
  if (
    !Number.isSafeInteger(view.period_revision) ||
    !Number.isSafeInteger(view.anchor_version) ||
    !Number.isSafeInteger(view.plan?.revision || 0)
  )
    throw new Error('revision_invalid')
  const owned = new Set(view.devices.map((d) => d.id))
  if (
    new Set(kept).size !== kept.length ||
    kept.some((id) => !owned.has(id)) ||
    kept.length !== Math.min(owned.size, target)
  )
    throw new Error('device_selection_required')
  return {
    command_id: commandID,
    expected_revision: view.plan?.revision || 0,
    period_id: view.period_id,
    period_revision: view.period_revision,
    anchor_version: view.anchor_version,
    target_limit: target,
    keep_device_ids: [...kept],
    registry_hash: view.registry_hash,
  }
}
