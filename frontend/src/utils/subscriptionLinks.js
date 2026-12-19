// Both UI entry points use the server-generated link. Never turn an encrypted
// app back into a plaintext copy when profile/config requests race or fail.
export function subscriptionLink(user, app) {
  const prepared = user?.app_links?.[app?.id];
  if (prepared) return app?.encrypted_links && !prepared.encrypted ? null : prepared;
  if (app?.encrypted_links) return null;
  const target = user?.subscription_url;
  if (!target) return null;
  let scheme = app?.scheme || ({ happ: 'happ://add/', incy: 'incy://add/', v2raytun: 'v2raytun://import/' })[app?.id] || '';
  if (/^(happ|incy):\/\/crypt/.test(scheme)) return null;
  if (scheme && !/[\/=?]$/.test(scheme)) scheme += '/';
  return { copy_url: target, import_url: scheme ? scheme + target : '', encrypted: false };
}
