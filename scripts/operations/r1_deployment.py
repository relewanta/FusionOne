#!/usr/bin/env python3
"""Read-only validation of the standalone R1 Compose runtime profile."""
import argparse,copy,json,re,subprocess,ipaddress
from pathlib import Path
PROFILE=Path(__file__).resolve().parents[2]/'deploy/r1/compose.yaml'

def require(value,message):
    if not value:raise ValueError(message)

def validate(config):
    services=config.get('services',{})
    require(set(services)=={'bot','frontend'},'expected standalone runtime pair')
    for name,service in services.items():
        require(re.fullmatch(r'(?:sha256:|[^\s]+@sha256:)[a-f0-9]{64}',service.get('image','')),'immutable image required')
        require(not service.get('build') and service.get('pull_policy')=='never','prepared images only')
        require(service.get('read_only') and 'ALL' in service.get('cap_drop',[]) and 'no-new-privileges:true' in service.get('security_opt',[]),'runtime confinement missing')
        require(service.get('user')==('10001:10001' if name=='bot' else '101:101'),'runtime UID mismatch')
        require(int(str(service.get('mem_limit',0)))>0 and int(str(service.get('memswap_limit',0)))==int(str(service.get('mem_limit',0))) and float(service.get('cpus',0))>0 and int(str(service.get('pids_limit',0)))>0,'explicit resource limits required')
        log=service.get('logging',{})
        require(log.get('driver')=='json-file' and log.get('options',{}).get('max-size') and int(log.get('options',{}).get('max-file',0))>0,'bounded logs required')
    bot=services['bot'];frontend=services['frontend']
    require('/livez' in ' '.join(bot.get('healthcheck',{}).get('test',[])),'backend liveness healthcheck required')
    require('/app/' in ' '.join(frontend.get('healthcheck',{}).get('test',[])),'frontend static healthcheck required')
    require(not bot.get('ports'),'backend host port forbidden')
    ports=frontend.get('ports',[])
    require(len(ports)==1 and ports[0].get('host_ip')=='127.0.0.1' and ports[0].get('target')==8080,'frontend loopback binding required')
    env=bot.get('environment',{})
    require(not ({'MIGRATION_DATABASE_URL','DB_PASSWORD','POSTGRES_PASSWORD','R1_SNAPSHOT_LOSS_ACK'} & set(env)),'operator-only credentials in runtime')
    log_mounts=[v for v in bot.get('volumes',[]) if v.get('target')=='/app/data/logs' and v.get('type')=='bind' and v.get('bind',{}).get('create_host_path') is False]
    require(env.get('FUSION_LOG_DIRECTORY')=='/app/data/logs' and len(log_mounts)==1,'private managed application log mount required')
    frontend_ip=ipaddress.IPv4Address(frontend.get('networks',{}).get('runtime',{}).get('ipv4_address',''))
    require(env.get('TRUSTED_PROXY_CIDRS')==str(frontend_ip)+'/32','backend proxy policy must match frontend address')
    required=['DATABASE_URL','R1_AUTH_REDIS_ADDR','JWT_ADMIN_SECRET','JWT_USER_SECRET','MFA_ACTIVE_KEY_ID','MFA_ENCRYPTION_KEYS','BOT_TOKEN','USER_DOMAIN','ADMIN_DOMAIN','MINI_APP_URL','R1_VERIFIED_CLOCK_SKEW','TELEGRAM_EXCHANGE_TTL_SECONDS','TELEGRAM_SESSION_TTL_SECONDS']
    require(all(env.get(k) for k in required),'incomplete runtime authentication configuration')
    upload_mounts=[v for v in bot.get('volumes',[]) if v.get('target')=='/app/data/uploads' and v.get('type')=='bind' and v.get('bind',{}).get('create_host_path') is False]
    require(len(bot.get('volumes',[]))==2 and len(upload_mounts)==1,'explicit uploads binding required')
    return {'status':'PASS_PROFILE_STRUCTURE_ONLY','production_ready':False,'gate_pass':False}

def render(env_file,project):
    r=subprocess.run(['docker','--host=unix:///var/run/docker.sock','compose','--env-file',str(env_file),'-f',str(PROFILE),'-p',project,'config','--format','json'],stdout=subprocess.PIPE,stderr=subprocess.PIPE,timeout=30)
    require(r.returncode==0,'Compose profile rendering failed; check required operator inputs')
    return json.loads(r.stdout)

def rollback_plan(current, previous, current_schema, previous_schema):
    """Read-only image rollback plan. A schema/data restore is never implied."""
    validate(current);validate(previous)
    require(all(re.fullmatch('[a-f0-9]{64}', x or '') for x in [current_schema,previous_schema]),'verified schema fingerprints required')
    require(current_schema==previous_schema,'schema rollback/compatibility not verified')
    before=copy.deepcopy(current);after=copy.deepcopy(previous)
    images={side:{name:c['services'][name]['image'] for name in ['bot','frontend']} for side,c in [('from',current),('to',previous)]}
    for c in [before,after]:
        for service in c['services'].values():service.pop('image')
    require(before==after,'rollback must preserve runtime secrets, data mounts, network and budgets')
    require(images['from']!=images['to'],'rollback target is the current image pair')
    return {'status':'PASS_READ_ONLY_ROLLBACK_PLAN','images':images,'schema_sha256':current_schema,'restore_database':False,'restore_uploads':False,'production_ready':False,'gate_pass':False,'required_before_apply':'approved compatible previous artifact; pause admissions; operator deployment authorization; post-change smoke'}

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--env-file',type=Path,required=True);p.add_argument('--project',default='fusion-r1-review');p.add_argument('--previous-env-file',type=Path);p.add_argument('--schema-sha256');p.add_argument('--previous-schema-sha256');args=p.parse_args()
    try:
        current=render(args.env_file,args.project)
        print(json.dumps(rollback_plan(current,render(args.previous_env_file,args.project),args.schema_sha256,args.previous_schema_sha256) if args.previous_env_file else validate(current)))
    except (ValueError,TypeError,KeyError):raise SystemExit('R1 deployment profile rejected; no services changed')
