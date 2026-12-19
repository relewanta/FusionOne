const fs=require('node:fs'),path=require('node:path'),os=require('node:os'),{spawn}=require('node:child_process')
const {randomUUID}=require('node:crypto')

// Chromium can start a separate process group and survive its Node driver.
// Broad discovery is restricted to the verified disposable PID namespace.
const scopeKey='FUSION_FIXTURE_PROCESS_SCOPE'
function requireFixtureNamespace(){
 if(process.platform!=='linux'||!fs.existsSync('/.dockerenv')||fs.readFileSync('/proc/1/comm','utf8').trim()!=='docker-init')throw Error('Fixture cleanup requires an initialized private PID namespace')
}
function cleanupFixtureScope(scope,knownPids){
 if(!/^[a-f0-9-]{36}$/.test(scope))throw Error('Invalid fixture process scope')
 if(!knownPids){if(process.env.FUSION_FIXTURE_PID_NAMESPACE!=='1')throw Error('Fixture namespace cleanup is not enabled');requireFixtureNamespace()}
 const remaining=()=>{
  const ids=knownPids||fs.readdirSync('/proc').filter(n=>/^\d+$/.test(n)).map(Number)
  return ids.flatMap(pid=>{
   if(!Number.isSafeInteger(pid)||pid<=1||pid===process.pid)return []
   try{
    const start=fs.readFileSync(`/proc/${pid}/stat`,'utf8').split(') ').pop().split(' ')[19]
    const env=fs.readFileSync(`/proc/${pid}/environ`,'utf8').split('\0')
    return env.includes(`${scopeKey}=${scope}`)?[{pid,start}]:[]
   }catch(error){if(['ENOENT','ESRCH','EACCES'].includes(error.code))return [];throw error}
  })
 }
 for(let attempt=0;attempt<20;attempt++){
  const owned=remaining();if(!owned.length)return
  for(const {pid,start} of owned)try{
   const current=fs.readFileSync(`/proc/${pid}/stat`,'utf8').split(') ').pop().split(' ')[19]
   if(current===start)process.kill(pid,'SIGKILL')
  }catch(error){if(!['ENOENT','ESRCH'].includes(error.code))throw error}
  Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,10)
 }
 if(remaining().length)throw Error('Fixture descendants did not stop')
}

// Expand only the repository's simple node/npm-run grammar; never invoke a
// shell or silently drop a leaf when an alias changes. All leaves are fixtures.
function expandSuite(scripts,name,stack=[]){
 if(stack.includes(name)||typeof scripts[name]!=='string')throw Error('Missing/cyclic fixture suite: '+name)
 const out=[]
 for(const raw of scripts[name].split('&&')){
  const command=raw.trim(),alias=command.match(/^npm run ([\w:-]+)$/),leaf=command.match(/^node (tests\/[\w/-]+\.cjs)$/)
  if(alias)out.push(...expandSuite(scripts,alias[1],[...stack,name]))
  else if(leaf&&!leaf[1].split('/').includes('..'))out.push({script:leaf[1],suite:name})
  else throw Error('Unsupported fixture command: '+name)
 }
 if(!out.length)throw Error('Empty fixture suite: '+name)
 return out
}
function defaultParallelism(){
 const cpuLimit=Math.max(1,os.availableParallelism())
 const memoryLimit=Math.max(1,Math.floor(os.totalmem()/(2.5*1024**3)))
 return Math.min(3,cpuLimit,memoryLimit)
}
function runEntry(entry,index,{cwd,output,timeout,scopedCleanup}){
 const start=Date.now(),id=String(index+1).padStart(2,'0')+'-'+path.basename(entry.script,'.cjs')
 const isolatedGroup=process.platform!=='win32',scope=scopedCleanup?randomUUID():null
 const env=scope?{...process.env,[scopeKey]:scope}:process.env
 return new Promise(resolve=>{
  let child,timedOut=false,errorCode=null,stdout='',stderr='',settled=false
  const killGroup=()=>{if(isolatedGroup&&child?.pid)try{process.kill(-child.pid,'SIGKILL')}catch(error){if(error.code!=='ESRCH')throw error}}
  const finish=(code,signal)=>{
   if(settled)return
   settled=true;clearTimeout(timer);killGroup()
   if(scope)try{cleanupFixtureScope(scope)}catch(error){errorCode=errorCode||'ECLEANUP';stderr+=String(error)+'\n'}
   fs.writeFileSync(path.join(output,id+'.stdout.log'),stdout)
   fs.writeFileSync(path.join(output,id+'.stderr.log'),stderr)
   resolve({...entry,id,status:!errorCode&&!timedOut&&!signal&&code===0?'PASS':'FAIL',exit_code:code??null,signal:signal||null,error_code:errorCode||(timedOut?'ETIMEDOUT':null),duration_ms:Date.now()-start,stdout_log:id+'.stdout.log',stderr_log:id+'.stderr.log'})
  }
  const timer=setTimeout(()=>{timedOut=true;killGroup()},timeout)
  try{
   child=spawn(process.execPath,[entry.script],{cwd,env,shell:false,detached:isolatedGroup,stdio:['ignore','pipe','pipe']})
   child.stdout.setEncoding('utf8');child.stderr.setEncoding('utf8')
   child.stdout.on('data',chunk=>{stdout+=chunk})
   child.stderr.on('data',chunk=>{stderr+=chunk})
   child.once('error',error=>{errorCode=error.code||'ESPAWN';stderr+=String(error)+'\n';finish(null,null)})
   child.once('close',(code,signal)=>finish(code,signal))
  }catch(error){errorCode=error.code||'ESPAWN';stderr+=String(error)+'\n';finish(null,null)}
 })
}
async function runSuite(plan,{cwd,output,timeout=180000,parallelism=defaultParallelism()}={}){
 if(!plan.length||!Number.isSafeInteger(timeout)||timeout<1||timeout>300000)throw Error('Invalid fixture run policy')
 if(!Number.isSafeInteger(parallelism)||parallelism<1||parallelism>3)throw Error('Invalid fixture parallelism')
 const scopedCleanup=process.env.FUSION_FIXTURE_PID_NAMESPACE==='1'
 if(scopedCleanup)requireFixtureNamespace()
 cwd=path.resolve(cwd||process.cwd());output=path.resolve(output||fs.mkdtempSync(path.join(os.tmpdir(),'fusion-fixture-smoke-')))
 fs.mkdirSync(output,{recursive:true,mode:0o700})
 const suiteStart=Date.now(),results=Array(plan.length);let next=0
 await Promise.all(Array.from({length:Math.min(parallelism,plan.length)},async()=>{
  while(next<plan.length){const index=next++;results[index]=await runEntry(plan[index],index,{cwd,output,timeout,scopedCleanup})}
 }))
 const summary={status:results.every(r=>r.status==='PASS')?'PASS':'FAIL',kind:'vite_api_fixture',production_acceptance:'UNRUN',required_scripts:plan.length,parallelism,total_duration_ms:Date.now()-suiteStart,results}
 fs.writeFileSync(path.join(output,'result.json'),JSON.stringify(summary,null,2)+'\n')
 return summary
}
module.exports={expandSuite,runSuite,cleanupFixtureScope}
