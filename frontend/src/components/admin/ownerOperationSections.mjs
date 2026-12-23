export function initialOwnerOperationSection(
  routeSection,
  allowedSections,
  visibleSections,
) {
  const allowed = Array.isArray(allowedSections) ? allowedSections : []
  const visible = Array.isArray(visibleSections)
    ? visibleSections.filter((id) => allowed.includes(id))
    : []
  const sections = visible.length ? visible : allowed

  return sections.includes(routeSection)
    ? routeSection
    : sections[0] || allowed[0] || 'overview'
}

export function isVisibleOwnerOperationSection(routeSection, visibleSections) {
  return (
    Array.isArray(visibleSections) && visibleSections.includes(routeSection)
  )
}
