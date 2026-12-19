import copy,unittest
from r1_deployment import validate,rollback_plan

def config():
    common={'image':'sha256:'+'a'*64,'pull_policy':'never','read_only':True,'cap_drop':['ALL'],'security_opt':['no-new-privileges:true'],'mem_limit':268435456,'memswap_limit':268435456,'cpus':1,'pids_limit':128,'logging':{'driver':'json-file','options':{'max-size':'1m','max-file':'2'}}}
    bot=copy.deepcopy(common);bot.update(user='10001:10001',healthcheck={'test':['CMD','wget','http://127.0.0.1:8081/livez']},volumes=[{'type':'bind','source':'/var/lib/remnawave-fusion/uploads','target':'/app/data/uploads','bind':{'create_host_path':False}},{'type':'bind','source':'/var/lib/remnawave-fusion/logs','target':'/app/data/logs','bind':{'create_host_path':False}}],environment={k:'synthetic' for k in ['DATABASE_URL','R1_AUTH_REDIS_ADDR','JWT_ADMIN_SECRET','JWT_USER_SECRET','MFA_ACTIVE_KEY_ID','MFA_ENCRYPTION_KEYS','BOT_TOKEN','USER_DOMAIN','ADMIN_DOMAIN','MINI_APP_URL','R1_VERIFIED_CLOCK_SKEW','TELEGRAM_EXCHANGE_TTL_SECONDS','TELEGRAM_SESSION_TTL_SECONDS']});bot['environment']['TRUSTED_PROXY_CIDRS']='172.30.247.10/32';bot['environment']['FUSION_LOG_DIRECTORY']='/app/data/logs'
    frontend=copy.deepcopy(common);frontend.update(user='101:101',networks={'runtime':{'ipv4_address':'172.30.247.10'}},healthcheck={'test':['CMD','wget','http://127.0.0.1:8080/app/']},ports=[{'host_ip':'127.0.0.1','target':8080}])
    return {'services':{'bot':bot,'frontend':frontend}}

class ProfileContracts(unittest.TestCase):
    def previous(self,current):
        c=copy.deepcopy(current);c['services']['bot']['image']='sha256:'+'b'*64;return c
    def test_rollback_plan_never_restores_data_or_promotes_gate(self):
        current=config();plan=rollback_plan(current,self.previous(current),'c'*64,'c'*64)
        self.assertFalse(plan['restore_database']);self.assertFalse(plan['restore_uploads']);self.assertFalse(plan['gate_pass'])
    def test_rollback_rejects_unknown_or_different_schema(self):
        c=config()
        for a,b in [(None,None),('c'*64,'d'*64)]:
            with self.assertRaises(ValueError):rollback_plan(c,self.previous(c),a,b)
    def test_rollback_rejects_secret_mount_and_budget_changes(self):
        c=config()
        for kind in ['secret','mount','budget']:
            old=self.previous(c)
            if kind=='secret':old['services']['bot']['environment']['JWT_ADMIN_SECRET']='different'
            if kind=='mount':old['services']['bot']['volumes'][0]['source']='/another-data-directory'
            if kind=='budget':old['services']['bot']['cpus']=2
            with self.assertRaisesRegex(ValueError,'preserve'):rollback_plan(c,old,'c'*64,'c'*64)
    def test_rollback_rejects_noop(self):
        with self.assertRaisesRegex(ValueError,'current image pair'):rollback_plan(config(),config(),'c'*64,'c'*64)
    def test_closed_readiness_does_not_stop_liveness_profile(self):
        self.assertFalse(validate(config())['production_ready'])
    def test_rendered_numeric_strings_accepted(self):
        c=config()
        for service in c['services'].values():
            for key in ['mem_limit','memswap_limit','pids_limit']:service[key]=str(service[key])
        self.assertFalse(validate(c)['gate_pass'])
    def test_mutable_image_rejected(self):
        c=config();c['services']['bot']['image']='app:latest'
        with self.assertRaisesRegex(ValueError,'immutable'):validate(c)
    def test_readiness_not_container_health(self):
        c=config();c['services']['bot']['healthcheck']['test'][-1]='http://127.0.0.1:8081/readyz'
        with self.assertRaisesRegex(ValueError,'liveness'):validate(c)
    def test_operator_credentials_not_loaded_into_runtime(self):
        c=config();c['services']['bot']['environment']['MIGRATION_DATABASE_URL']='synthetic'
        with self.assertRaisesRegex(ValueError,'operator-only'):validate(c)
    def test_public_bind_and_unbounded_resources_rejected(self):
        c=config();c['services']['frontend']['ports'][0]['host_ip']='0.0.0.0'
        with self.assertRaisesRegex(ValueError,'loopback'):validate(c)
        c=config();c['services']['bot']['pids_limit']=0
        with self.assertRaisesRegex(ValueError,'resource'):validate(c)
    def test_backend_proxy_policy_cannot_trust_everyone(self):
        c=config();c['services']['bot']['environment']['TRUSTED_PROXY_CIDRS']='0.0.0.0/0'
        with self.assertRaisesRegex(ValueError,'proxy policy'):validate(c)
    def test_missing_auth_is_not_a_working_profile(self):
        c=config();del c['services']['bot']['environment']['R1_AUTH_REDIS_ADDR']
        with self.assertRaisesRegex(ValueError,'authentication'):validate(c)
    def test_application_logs_require_private_bind_mount(self):
        c=config();c['services']['bot']['volumes']=[v for v in c['services']['bot']['volumes'] if v['target']!='/app/data/logs']
        with self.assertRaisesRegex(ValueError,'private managed application log'):validate(c)

if __name__=='__main__':unittest.main()
