#!/usr/bin/env python3
"""Fail-closed inventory of shipped frontend HTTP consumers against CanonicalIngress."""
import argparse, hashlib, json, re
from pathlib import Path
ROOT=Path(__file__).resolve().parents[2]
TRANSPORT=re.compile(r'\bapi\.(get|post|put|delete|patch|head)\s*\(')
LITERAL=re.compile(r'\s*([\x27\x22`])(.*?)\1',re.S)
def normalized(path):return re.sub(r'\{[^}]+\}','{}',path)
def require(ok,reason):
 if not ok:raise ValueError(reason)
def canonical_routes(root=ROOT):
 source=(root/'internal/r1profile/canonical_auth.go').read_text()
 routes=re.findall(r'\broutes\.HandleFunc\(\s*"((?:GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS) /[^"\n]+)"',source)
 require(routes,'CanonicalIngress route registry was not found')
 require(len(routes)==len(set(routes)),'duplicate CanonicalIngress route registration')
 return routes
def inventory(sources,routes):
 result=[]
 for name,raw in sorted(sources.items()):
  if re.search(r'\bfetch\s*\(',raw):
   # MFA enrollment recovery deliberately avoids the shared authenticated
   # client: the one-time link must not enter auth interceptors or storage.
   if name=='frontend/src/views/AdminMFARecoveryView.vue':
    require("credentials: 'omit'" in raw and "cache: 'no-store'" in raw and "referrerPolicy: 'no-referrer'" in raw and "'/admin/mfa/recovery/start'" in raw and "'/admin/mfa/recovery/complete'" in raw,'unreviewed frontend transport: '+name)
    direct_routes=('POST /api/admin/mfa/recovery/start','POST /api/admin/mfa/recovery/complete')
   elif name=='frontend/src/features/legal/components/LegalDocumentViewer.vue':
    # The public legal viewer uses fetch to avoid caching potentially stale
    # published text. Keep it same-origin, uncached and restricted to the
    # versioned public document route with an explicit kind allowlist.
    require("credentials: 'same-origin'" in raw and "cache: 'no-store'" in raw and "url.origin !== window.location.origin" in raw and r"^\/api\/public\/legal\/[a-f0-9]{64}\/" in raw and "(terms|rules|privacy)" in raw,'unreviewed frontend transport: '+name)
    direct_routes=('GET /api/public/legal/{version}/{kind}',)
   else:
    raise ValueError('unreviewed frontend transport: '+name)
   for route in direct_routes:
    require(any(normalized(route)==normalized(item) for item in routes),'frontend endpoint absent from baseline: '+route)
    result.append(dict(caller=name,line=raw[:raw.index('fetch(')].count('\n')+1,route=route,dynamic_capability=False))
  require(not re.search(r'\baxios\.(get|post|put|delete|request)\s*\(',raw),'unreviewed frontend transport: '+name)
  for literal in re.finditer(r"(['\"])(/api/[^'\"\s]*)\1",raw):
   target=literal[2].split('?')[0]
   if name=='frontend/src/utils/guideImage.js' and target in ('/api/web/','/api/admin/'):
    require("/^\\/api\\/web\\/guide-images\\/[a-f0-9-]{36}$/.test(url)" in raw,'guide capability path guard changed')
    target+='guide-images/{id}'
   key='GET '+target
   require(any(normalized(key)==normalized(route) for route in routes),'direct frontend URL absent from baseline: '+key)
   result.append(dict(caller=name,line=raw[:literal.start()].count('\n')+1,route=key,dynamic_capability='{' in target,direct_link=True))
  imports=re.findall(r"import\s+([A-Za-z_$][\w$]*)\s+from\s+['\"]([^'\"]+)['\"]",raw)
  clients=[alias for alias,module in imports if module.endswith('client.js') or module in ('@/api','@/api/index.js')]
  require(all(alias=='api' for alias in clients),'transport alias requires review: '+name)
  if not clients:continue
  require(not set(re.findall(r'\bapi\.([A-Za-z_$][\w$]*)\s*\(',raw))-{'get','post','put','delete','patch','head'},'unreviewed transport method: '+name)
  for call in TRANSPORT.finditer(raw):
   tail=raw[call.end():];literal=LITERAL.match(tail);dynamic=False
   if literal:
    value=literal[2];path='/api'+value.split('?')[0];path=re.sub(r'\$\{.*?\}','{dynamic}',path)
    if re.match(r'\s*\+\s*encodeURIComponent\(',tail[literal.end():]):path+='{dynamic}'
    require(value.startswith('/') and '${' not in path,'unresolved endpoint: '+name)
   else:
    require(name=='frontend/src/components/support/SupportDownload.vue' and tail.startswith("path.replace(/^\\/api/, ''), {") and 'supportDownloadTarget(props.src, location.origin)' in raw,'unresolved dynamic endpoint: '+name)
    path='/api/files/{id}';dynamic=True
   key=call[1].upper()+' '+path
   require(any(normalized(key)==normalized(route) for route in routes),'frontend endpoint absent from baseline: '+key)
   result.append(dict(caller=name,line=raw[:call.start()].count('\n')+1,route=key,dynamic_capability=dynamic))
  require(not re.search(r'\bapi\s*\[',raw),'computed transport method requires review: '+name)
 require(result,'empty frontend inventory')
 return result
def scan(root=ROOT):
 paths=sorted(p for p in (root/'frontend/src').rglob('*') if p.is_file() and p.suffix in ['.js','.vue','.ts'])
 sources={str(p.relative_to(root)):p.read_text() for p in paths}
 routes=canonical_routes(root)
 require("export { default } from './client.js'" in sources['frontend/src/api/index.js'],'API barrel target changed')
 result=inventory(sources,routes)
 # The sole variable URL is restricted to a same-origin file capability.
 guard=sources['frontend/src/utils/supportDownload.js']
 require("url.origin === origin && /^\\/api\\/files\\/[^/]+$/.test(url.pathname)" in guard,'dynamic download route guard changed; review required')
 require(sources['frontend/src/api/client.js'].count("baseURL: '/api'")==1,'API base changed')
 return dict(status='PASS',consumer_calls=len(result),unique_routes=len({r['route'] for r in result}),consumers=result,source_sha256={n:hashlib.sha256(raw.encode()).hexdigest() for n,raw in sources.items()},canonical_ingress_sha256=hashlib.sha256((root/'internal/r1profile/canonical_auth.go').read_bytes()).hexdigest(),scope='current frontend methods/paths compared directly with registered CanonicalIngress routes and explicit same-origin file capability',external_e2e=False)
if __name__=='__main__':
 p=argparse.ArgumentParser();p.add_argument('--output',required=True,type=Path);a=p.parse_args()
 with a.output.open('x')as f:f.write(json.dumps(scan(),indent=2)+'\n')
