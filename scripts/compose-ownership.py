#!/usr/bin/env python3
"""Signed local ownership checks. Docker output is deliberately allowlisted."""
import json
import os
from pathlib import Path
import shlex
import shutil
import subprocess
import sys

SERVICES={'cax','postgres','fixture','gateway','agency-a','agency-b','agency-c','agency-d','operator'}


def docker(*args):
    return subprocess.check_output(['docker',*args],text=True,timeout=30).strip()


def operator_env(root):
    values={'PATH':os.environ['PATH']}
    path=root/'env/operator.env'
    if path.is_symlink() or path.stat().st_mode & 0o077:raise ValueError('Unsafe operator environment')
    for line in path.read_text().splitlines():
        key,value=line.split('=',1)
        if key not in ['CAX_OPERATOR_TOKEN_'+s for s in 'ABCD']:raise ValueError('Unexpected operator credential')
        values[key]=value
    return values


def marker(root,action='inspect',resource_file=None):
    command=[str(root/'bin/devsetup'),'--project-action',action,'--keys-dir',str(root/'keys'),'--manifest-file',str(root/'config.jws')]
    if action=='init':command+=['--project-name',os.environ['CAX_COMPOSE_PROJECT']]
    if resource_file:command+=['--resource-file',str(resource_file)]
    result=subprocess.run(command,env=operator_env(root),capture_output=True,text=True,timeout=10)
    if result.returncode:raise ValueError('Signed local project/operator verification failed')
    data=json.loads(result.stdout)
    if data['root']!=str(root) or data['project']!=os.environ['CAX_COMPOSE_PROJECT'] or data['profile']!='fixture':raise ValueError('Project identity mismatch')
    return data


def desktop_context():
    if sys.platform!='darwin':return False
    home=str(Path.home())
    expected={'unix://'+home+'/.docker/run/docker.sock','unix://'+home+'/.docker/desktop/docker.sock'}
    if os.environ.get('DOCKER_HOST') and os.environ['DOCKER_HOST'] not in expected:return False
    endpoint=docker('context','inspect','--format','{{.Endpoints.docker.Host}}')
    return endpoint in expected and docker('info','--format','{{.OperatingSystem}}|{{.OSType}}')=='Docker Desktop|linux'


def snapshot(project,include_images=True):
    selector='label=com.docker.compose.project='+project
    ids=docker('ps','-aq','--filter',selector).split()
    containers=[]
    template='{"id":{{json .Id}},"name":{{json .Name}},"labels":{{json .Config.Labels}},"running":{{json .State.Running}},"mounts":{{json .Mounts}},"networks":{{json .NetworkSettings.Networks}},"network_mode":{{json .HostConfig.NetworkMode}}}'
    for identity in ids:containers.append(json.loads(docker('container','inspect','--format',template,identity)))
    networks=[]
    for identity in docker('network','ls','-q','--filter',selector).split():networks+=json.loads(docker('network','inspect',identity))
    volumes=[]
    for name in docker('volume','ls','-q','--filter',selector).split():volumes+=json.loads(docker('volume','inspect',name))
    images=[]
    for suffix in (('cax','fixture','gateway','agency','operator') if include_images else ()):
        name=project+'-'+suffix+':local'
        result=subprocess.run(['docker','image','inspect','--format','{"Id":{{json .Id}},"Labels":{{json .Config.Labels}}}',name],capture_output=True,text=True,timeout=10)
        if result.returncode==0:
            item=json.loads(result.stdout);item['Name']=name;images.append(item)
        elif 'No such image' not in result.stderr:raise ValueError('Image ownership unresolved')
    return dict(containers=containers,networks=networks,volumes=volumes,images=images,desktop_alias=desktop_context())


def expected_mounts(root,service,project):
    if service=='postgres':return {('volume',project+'_postgres','/var/lib/postgresql/data',True),('bind',root+'/db-init','/run/cax-secrets',False)}
    if service=='fixture':return {('bind',root+'/keys/public','/run/fixture-public',False)}
    return {('bind',root+'/layouts/'+service,'/run/cax',False),('bind',root+'/config','/run/config',False)}


def validate(project,state,creating=False):
    name,root,run=project['project'],project['root'],project['run_id']
    labels={'com.docker.compose.project':name,'org.cax.local.state':root,'org.cax.local.run':run}
    inventory=[]
    cax_ids={c['id'] for c in state['containers'] if c.get('labels',{}).get('com.docker.compose.service')=='cax'}
    for kind,key in [('container','containers'),('network','networks'),('volume','volumes'),('image','images')]:
        for item in state.get(key,[]):
            actual=item.get('labels' if kind=='container' else 'Labels') or {}
            expected_labels=labels if kind!='image' else {'org.cax.local.project':name,'org.cax.local.run':run}
            if any(actual.get(k)!=v for k,v in expected_labels.items()):raise ValueError('Resource ownership labels mismatch')
            service=''
            if kind=='container':
                service=actual.get('com.docker.compose.service')
                if service not in SERVICES:raise ValueError('Unknown project service')
                expected=expected_mounts(root,service,name)
                sources={mount[1] for mount in expected if mount[0]=='bind'}
                def source(mount):
                    if mount['Type']=='volume':return mount.get('Name')
                    value=mount['Source']
                    # Docker Desktop may expose its VM prefix for the official
                    # Postgres entrypoint. Accept only an EXACT expected source.
                    if state.get('desktop_alias') is True and value.startswith('/host_mnt/') and value[len('/host_mnt'):] in sources:return value[len('/host_mnt'):]
                    return value
                mounts={(m['Type'],source(m),m['Destination'],m['RW']) for m in item['mounts']}
                if len(mounts)!=len(item['mounts']) or mounts!=expected:raise ValueError('Unknown or writable bind mount')
                if service=='cax':
                    if set(item['networks'])!={name+'_local'} or item['network_mode']!=name+'_local':raise ValueError('Unknown network attachment')
                elif item['network_mode'] not in {'container:'+identity for identity in cax_ids}:raise ValueError('Unknown shared network namespace')
                identity,resource_name=item['id'],item['name'].removeprefix('/')
                if not resource_name.startswith(name+'-'):raise ValueError('Unknown container name')
            elif kind=='network':
                identity,resource_name=item['Id'],item['Name']
                if resource_name!=name+'_local' or item['Driver']!='bridge' or not set(item.get('Containers') or {}).issubset({c['id'] for c in state['containers']}):raise ValueError('Unknown network ownership')
            elif kind=='image':
                identity,resource_name=item['Id'].removeprefix('sha256:'),item['Name']
                if resource_name not in {name+'-'+s+':local' for s in ('cax','fixture','gateway','agency','operator')}:raise ValueError('Unknown project image')
            else:
                identity=resource_name=item['Name']
                if resource_name!=name+'_postgres' or item['Driver']!='local' or item.get('Options'):raise ValueError('Unknown volume ownership')
            entry={'kind':kind,'id':identity,'name':resource_name}
            if service:entry['service']=service
            if not creating and entry not in project['resources']:raise ValueError('Resource is absent from signed inventory')
            inventory.append(entry)
    return inventory


def check_volume_users(project,state):
    owned={c['id'] for c in state['containers']}
    for volume in state['volumes']:
        users=set(docker('ps','-aq','--no-trunc','--filter','volume='+volume['Name']).split())
        if not users.issubset(owned):raise ValueError('Volume has an unrelated container user')
    # Bind users outside this project must also prevent removal of private state.
    template='{{json .Mounts}}'
    for identity in docker('ps','-aq','--no-trunc').split():
        if identity in owned:continue
        for mount in json.loads(docker('container','inspect','--format',template,identity)):
            source=mount.get('Source','')
            if mount['Type']=='bind' and any(source==root or source.startswith(root+'/') for root in (project['root'],'/host_mnt'+project['root'])):raise ValueError('State is mounted by an unrelated container')


def main():
    action=sys.argv[1]
    root=Path(os.environ['CAX_COMPOSE_DIR'])
    if root.resolve()!=root or root.is_symlink() or root.stat().st_mode & 0o777!=0o700:raise ValueError('Unsafe project root')
    project=marker(root,'init' if action=='init' else 'inspect')
    if action=='init':
        shutil.copy2(root/'local-project.jws',root/'config/local-project.jws')
        print(project['run_id']);return
    state=snapshot(project['project'])
    inventory=validate(project,state,action=='seal')
    if action=='stopped' and any(c['running'] for c in state['containers']):raise ValueError('Running project must be explicitly stopped before building')
    check_volume_users(project,state)
    if action=='seal':
        resource_file=root/'resources.next.json'
        with open(resource_file,'x') as output:json.dump(inventory,output)
        try:project=marker(root,'seal',resource_file)
        finally:resource_file.unlink()
        shutil.copy2(root/'local-project.jws',root/'config/local-project.jws')
    elif action=='destroy':
        if os.environ.get('CAX_CONFIRM_PROJECT')!=project['project']:raise ValueError('Explicit project confirmation required')
        if any(c['running'] for c in state['containers']):raise ValueError('Refusing destructive reset of running project')
        for c in state['containers']:docker('container','rm',c['id'])
        for n in state['networks']:docker('network','rm',n['Id'])
        for v in state['volumes']:docker('volume','rm',v['Name'])
        for item in state.get('images',[]):docker('image','rm',item['Name'])
        remaining=snapshot(project['project'])
        if any(remaining[k] for k in ('containers','networks','volumes','images')):raise ValueError('Project resources remain unresolved')
        check_volume_users(project,dict(containers=[],volumes=[]))
        shutil.rmtree(root)
        print(json.dumps({'destroyed':project['project'],'provider_accounts_unchanged':True}));return
    elif action not in ('check','inspect','run-id','stopped'):raise ValueError('Unknown ownership operation')
    if action=='run-id':print(project['run_id']);return
    print(json.dumps({'version':'1.0.0','project':project['project'],'profile':project['profile'],'running':sum(c['running'] for c in state['containers']),'containers':len(state['containers']),'networks':len(state['networks']),'volumes':len(state['volumes'])}))

if __name__=='__main__':
    os.umask(0o077)
    try:main()
    except Exception:
        print('Owned Compose operation rejected; private state and unresolved resources are retained.',file=sys.stderr)
        raise SystemExit(1)
