export function orderTariffsByAdmin(tariffs) {
  return [...(Array.isArray(tariffs) ? tariffs : [])].sort(
    (a, b) =>
      Number(a?.sort_order ?? 0) - Number(b?.sort_order ?? 0) ||
      Number(a?.duration_days ?? 0) - Number(b?.duration_days ?? 0) ||
      String(a?.id ?? '').localeCompare(String(b?.id ?? '')),
  )
}
