import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { spawn } from 'node:child_process'
import { randomUUID } from 'node:crypto'
import runner from '../helpers/fixtureSmokeRunner.cjs'
const {expandSuite,runSuite,cleanupFixtureScope}=runner

test('aliases expand without shell execution and cycles/missing/unsupported commands fail',()=>{
 assert.deepEqual(expandSuite({all:'npm run child && node tests/b.cjs',child:'node tests/a.cjs'},'all').map(p=>p.script),['tests/a.cjs','tests/b.cjs'])
 for(const scripts of [{all:'npm run all'},{all:'npm run missing'},{all:'echo skipped'},{all:'node tests/a.cjs; true'},{all:''}])assert.throws(()=>expandSuite(scripts,'all'))
})
test('every script gets actual exit/signal/log status, including after failure',async()=>{
 const dir=fs.mkdtempSync(path.join(os.tmpdir(),'fixture-runner-test-'))
 try{
  fs.mkdirSync(path.join(dir,'tests'))
  fs.writeFileSync(path.join(dir,'tests/pass.cjs'),'console.log("passed")')
  fs.writeFileSync(path.join(dir,'tests/fail.cjs'),'console.error("failed");process.exitCode=7')
  fs.writeFileSync(path.join(dir,'tests/timeout.cjs'),'setTimeout(()=>{},5000)')
  const plan=['pass','fail','timeout','pass'].map(n=>({script:'tests/'+n+'.cjs',suite:'synthetic'}))
  const result=await runSuite(plan,{cwd:dir,output:path.join(dir,'results'),timeout:500,parallelism:2})
  assert.equal(result.status,'FAIL');assert.equal(result.production_acceptance,'UNRUN')
  assert.deepEqual(result.results.map(r=>r.status),['PASS','FAIL','FAIL','PASS'])
  assert.equal(result.results[1].exit_code,7);assert.equal(result.results[2].error_code,'ETIMEDOUT')
  assert.match(fs.readFileSync(path.join(dir,'results',result.results[1].stderr_log),'utf8'),/failed/)
  assert.equal(JSON.parse(fs.readFileSync(path.join(dir,'results/result.json'))).required_scripts,4)
 }finally{fs.rmSync(dir,{recursive:true,force:true})}
})

test('timeout terminates descendant processes before the next browser script', {skip:process.platform==='win32'}, async()=>{
 const dir=fs.mkdtempSync(path.join(os.tmpdir(),'fixture-process-group-'))
 try {
  fs.mkdirSync(path.join(dir,'tests'))
  const heartbeat=path.join(dir,'heartbeat')
  fs.writeFileSync(path.join(dir,'tests/child.cjs'),`const fs=require('node:fs');fs.writeFileSync(${JSON.stringify(heartbeat)},'ready');setInterval(()=>fs.appendFileSync(${JSON.stringify(heartbeat)},'.'),20)`)
  fs.writeFileSync(path.join(dir,'tests/parent.cjs'),`require('node:child_process').spawn(process.execPath,['tests/child.cjs'],{stdio:'ignore'});setInterval(()=>{},1000)`)
  const result=await runSuite([{script:'tests/parent.cjs',suite:'synthetic'}],{cwd:dir,output:path.join(dir,'result'),timeout:1500})
  assert.equal(result.results[0].error_code,'ETIMEDOUT')
  assert(fs.existsSync(heartbeat),'descendant must actually start')
  await new Promise(r=>setTimeout(r,50));const stopped=fs.readFileSync(heartbeat,'utf8')
  await new Promise(r=>setTimeout(r,150));assert.equal(fs.readFileSync(heartbeat,'utf8'),stopped,'orphan must not continue running')
 } finally { fs.rmSync(dir,{recursive:true,force:true}) }
})

test('independent fixture scripts run concurrently under the selected worker limit',async()=>{
 const dir=fs.mkdtempSync(path.join(os.tmpdir(),'fixture-runner-parallel-'))
 try{
  fs.mkdirSync(path.join(dir,'tests'))
  for(const name of ['first','second'])fs.writeFileSync(path.join(dir,'tests',name+'.cjs'),`const fs=require('node:fs');fs.writeFileSync(${JSON.stringify(path.join(dir,name+'.started'))},String(Date.now()));setTimeout(()=>{},400)`)
  const result=await runSuite(['first','second'].map(name=>({script:`tests/${name}.cjs`,suite:'synthetic'})),{cwd:dir,output:path.join(dir,'results'),timeout:2000,parallelism:2})
  assert.equal(result.status,'PASS');assert.equal(result.parallelism,2)
  const starts=['first','second'].map(name=>Number(fs.readFileSync(path.join(dir,name+'.started'),'utf8')))
  assert(Math.abs(starts[0]-starts[1])<300,'both independent scripts must start in the same worker window')
 }finally{fs.rmSync(dir,{recursive:true,force:true})}
})

test('scoped cleanup stops an escaped process group and preserves an unrelated heartbeat', {skip:process.platform!=='linux'}, async()=>{
 const dir=fs.mkdtempSync(path.join(os.tmpdir(),'fixture-escaped-')),children=[],scope=randomUUID()
 try{
  for(const [name,tag] of [['owned',scope],['unrelated',randomUUID()]]){
   const file=path.join(dir,name)
   const child=spawn(process.execPath,['-e',`const fs=require('fs');fs.writeFileSync(${JSON.stringify(file)},'ready');setInterval(()=>fs.appendFileSync(${JSON.stringify(file)},'.'),20)`],{detached:true,stdio:'ignore',env:{...process.env,FUSION_FIXTURE_PROCESS_SCOPE:tag}})
   children.push(child)
  }
  const deadline=Date.now()+5000
  while(children.some((_,i)=>!fs.existsSync(path.join(dir,i?'unrelated':'owned')))){
   assert(Date.now()<deadline,'both actual processes must start');await new Promise(r=>setTimeout(r,20))
  }
  cleanupFixtureScope(scope,children.map(c=>c.pid))
  await new Promise(r=>setTimeout(r,50))
  const own=fs.readFileSync(path.join(dir,'owned'),'utf8'),other=fs.readFileSync(path.join(dir,'unrelated'),'utf8')
  await new Promise(r=>setTimeout(r,150))
  assert.equal(fs.readFileSync(path.join(dir,'owned'),'utf8'),own)
  assert(fs.readFileSync(path.join(dir,'unrelated'),'utf8').length>other.length,'unmatched scope must remain alive')
 }finally{
  for(const child of children)try{process.kill(child.pid,'SIGKILL')}catch(error){if(error.code!=='ESRCH')throw error}
  fs.rmSync(dir,{recursive:true,force:true})
 }
})
