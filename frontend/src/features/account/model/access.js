export function hasPaidSubscription(profile) {
  return profile?.has_active_vpn === true && profile?.has_bought === true
}

export function subscriptionState(profile, now = Date.now()) {
  if (profile?.has_active_vpn === true)
    return profile.has_bought === true ? 'active' : 'trial'

  const expiry = Date.parse(profile?.user?.expire_at || '')
  if (profile?.has_bought === true && Number.isFinite(expiry)) {
    if (expiry <= now) return 'expired'
    if (profile.user.is_active === false) return 'paused'
  }
  return profile?.has_bought === true ? 'unavailable' : 'none'
}
