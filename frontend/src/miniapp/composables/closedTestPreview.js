// Explicit server TEST policy allows presentation only, never legal acceptance.
export function closedTestPreview(config, profile) {
  return Boolean(
    config?.closed_test_readonly === true &&
      config?.documents_ready === false &&
      typeof profile?.user?.id === 'string' &&
      profile.user.id,
  )
}
