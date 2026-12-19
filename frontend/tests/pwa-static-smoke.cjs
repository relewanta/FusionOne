const fs = require('node:fs')
const path = require('node:path')
const assert = require('node:assert/strict')

const dist = path.resolve('dist')
const read = (name) => fs.readFileSync(path.join(dist, name), 'utf8')
for (const file of [
  'index.html',
  'app.html',
  'admin.html',
  'account.html',
  'pwa-sw.js',
  'pwa-offline.html',
]) {
  assert.ok(fs.existsSync(path.join(dist, file)), `missing ${file}`)
}

const admin = read('admin.html')
const account = read('account.html')
assert.match(admin, /app=admin/)
assert.match(account, /app=account/)
assert.match(admin, /viewport-fit=cover/)
assert.match(account, /viewport-fit=cover/)
assert.match(admin, /apple-mobile-web-app-capable" content="yes"/)
assert.match(account, /apple-mobile-web-app-capable" content="yes"/)
assert.doesNotMatch(
  read('app.html'),
  /pwa\/manifest|pwa-sw\.js|Установить приложение/,
)
const installButton = fs.readFileSync(
  path.resolve('src/components/pwa/PwaInstallButton.vue'),
  'utf8',
)
assert.match(
  installButton,
  /installAvailable \? 'Установить приложение' : 'Как установить'/,
)
assert.match(installButton, /обычный ярлык с отметкой браузера/)
assert.doesNotMatch(
  installButton,
  /«Установить приложение» или «Добавить на главный экран»/,
)

const worker = read('pwa-sw.js')
assert.match(worker, /fusion-\$\{app\}-static/)
assert.match(worker, /request\.method !== 'GET'/)
assert.match(worker, /url\.pathname\.startsWith\('\/api\/'\)/)
assert.match(worker, /url\.pathname === '\/logo\.png'/)
assert.doesNotMatch(
  worker,
  /Background Sync|sync'|fetch\([^)]*method:\s*['"]POST/i,
)

const offline = read('pwa-offline.html')
assert.match(offline, /Нет подключения к интернету/)
assert.match(offline, /form method="get"/)
assert.doesNotMatch(offline, /on(?:click|load|error)=/i)

const nginx = fs.readFileSync(path.resolve('nginx.conf'), 'utf8')
const legalRoute = /^\/documents\/(terms|rules|privacy)(\/[a-f0-9]{64})?\/?$/
const legalLocation = nginx.match(/location ~ "([^\"]*\/documents[^\"]*)"/)
assert.ok(
  legalLocation,
  'public legal document routes must reach the SPA shell',
)
const configuredLegalRoute = new RegExp(legalLocation[1])
for (const route of [
  '/documents/terms',
  '/documents/privacy',
  '/documents/rules/' + 'a'.repeat(64),
]) {
  assert.match(route, legalRoute)
  assert.match(route, configuredLegalRoute)
}
for (const route of ['/documents/other', '/documents/terms/not-a-version']) {
  assert.doesNotMatch(route, legalRoute)
  assert.doesNotMatch(route, configuredLegalRoute)
}

console.log(
  'PWA/static routing smoke PASS: separate shells, Mini App exclusion, public legal deep links, offline fallback and cache restrictions',
)
