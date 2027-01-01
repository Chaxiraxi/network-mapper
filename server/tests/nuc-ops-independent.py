#!/usr/bin/env python3
"""Disposable, offline release/restore oracle. Never uses production paths or volumes."""
import argparse
import hashlib
import json
import os
import subprocess
import sys
import time
import uuid


SIDECAR = r'''
import csv, hashlib, io, json, sys, time, urllib.error, urllib.request, uuid, zipfile
mode, version, stamp = sys.argv[1], sys.argv[2], int(sys.argv[3])
base='http://127.0.0.1:8080'
device='01210000-0000-4000-8000-000000000001'
ids=['01210000-0000-4000-8000-000000000011','01210000-0000-4000-8000-000000000012','01210000-0000-4000-8000-000000000013']
password='Fixture-only-password-0121!'
def request(path, method='GET', data=None, headers=None, expected=200):
    req=urllib.request.Request(base+path,data=data,method=method,headers=headers or {})
    try:
        with urllib.request.urlopen(req,timeout=15) as r: code,body,head=r.status,r.read(),r.headers
    except urllib.error.HTTPError as e: code,body,head=e.code,e.read(),e.headers
    assert code==expected, (path,code,expected,body[:200])
    return body,head
def jsonreq(path,method='GET',obj=None,headers=None,expected=200):
    h={'Content-Type':'application/json'}; h.update(headers or {})
    body,_=request(path,method,None if obj is None else json.dumps(obj).encode(),h,expected)
    return json.loads(body) if body else None
def login(user):
    raw,head=request('/api/v1/auth/login','POST',json.dumps({'username':user,'password':password}).encode(),
        {'Content-Type':'application/json','X-Network-Mapper-Web':'1'})
    cookie=head.get('Set-Cookie'); assert cookie
    return cookie.split(';',1)[0]
def web(cookie): return {'Cookie':cookie,'X-Network-Mapper-Web':'1'}
def bearer():
    response=jsonreq('/api/v1/auth/login','POST',{'username':'alpha','password':password})
    assert response.get('token')
    return {'Authorization':'Bearer '+response['token'],'X-Device-Id':device}
def archive(index):
    start=stamp+index*120000
    metadata={'formatVersion':1,'uuid':ids[index],'id':1,'status':'completed',
              'startedUtcMs':start,'endedUtcMs':start+60000,'profile':{'device':'Synthetic'}}
    csvdata=io.StringIO(newline=''); writer=csv.writer(csvdata,lineterminator='\n')
    writer.writerow(['id','utcMs','elapsedNanos','kind','json'])
    for i in range(61):
        sample={'status':'online','operator':'22801','latitude':46.8,'longitude':6.6+index*.01,'accuracy':3}
        writer.writerow([i+1,start+i*1000,i*1000000000,'sample',json.dumps(sample,separators=(',',':'))])
    result=io.BytesIO()
    with zipfile.ZipFile(result,'w',zipfile.ZIP_DEFLATED) as z:
        for name,content in [('metadata.json',json.dumps(metadata)),('observations.csv',csvdata.getvalue())]:
            entry=zipfile.ZipInfo('session-1/'+name,(2020,1,1,0,0,0));entry.create_system=3
            z.writestr(entry,content,compress_type=zipfile.ZIP_DEFLATED)
    return result.getvalue()
def upload(cookie,index):
    payload=archive(index); h=web(cookie); h.update({'Content-Type':'application/zip','X-Device-Id':device})
    request('/api/v1/trips','POST',payload,h,201)
def authenticate_legacy():
    request('/v1/capabilities',headers={'Authorization':'Bearer wrong-fixture-token'},expected=401)
    payload,_=request('/v1/capabilities',headers={'Authorization':'Bearer synthetic-legacy-0121'})
    caps=json.loads(payload); assert caps['apiVersion']==1 and caps['serverVersion']==version
    test=str(uuid.uuid4()); headers={'Authorization':'Bearer synthetic-legacy-0121'}
    download=urllib.request.Request(base+'/v1/download?testId='+test+'&streamId=0&durationMs=1',headers=headers)
    with urllib.request.urlopen(download,timeout=15) as response:
        data=response.read(65536)
    assert 0 < len(data) <= 65536
    headers['Content-Type']='application/octet-stream'
    ack,_=request('/v1/upload?testId='+test+'&streamId=0&warmupMs=0','POST',bytes(2048),headers)
    assert json.loads(ack)['receivedBytes']==2048
def alpha_state(cookie,expected_ids,post):
    token=bearer()
    trips=jsonreq('/api/v1/trips',headers=web(cookie))['trips']
    assert {t['uuid'] for t in trips}==set(expected_ids)
    for i in ([0,2] if post else [0,1]):
        body,_=request('/api/v1/trips/'+ids[i]+'/archive',headers=token)
        assert hashlib.sha256(body).digest()==hashlib.sha256(archive(i)).digest()
    settings=jsonreq('/api/v1/community/settings',headers=web(cookie))
    assert settings['participation']==('suspended' if post else 'active')
    assert settings['access'] is (not post)
    if post:
        assert settings['access'] is False
        request('/api/v1/community/map?resolution=12&bbox=6,46,7,47',headers=web(cookie),expected=403)
    prefs=jsonreq('/api/v1/map/preferences',headers=web(cookie))
    assert prefs['indicator']==('quality' if post else 'cumulative')
    assert prefs['missingStyle']==('hatched' if post else 'gray')
    policy=jsonreq('/api/v1/auth/registration')
    assert policy['mode']==('open' if post else 'closed')
    if post:
        login('gamma')
        changes=jsonreq('/api/v1/sync?since=0',headers=token)['changes']
        assert any(c['uuid']==ids[1] and c['deleted'] for c in changes)
def ready():
    for _ in range(100):
        try:
            request('/api/v1/auth/registration');return
        except (OSError,AssertionError): time.sleep(.1)
    raise RuntimeError('isolated service failed to start')
ready(); authenticate_legacy(); alice=login('alpha'); login('beta')
privacy,headers=request('/confidentialite')
assert b'Chaxiraxi' in privacy and 'no-store' in headers.get('Cache-Control','').lower()
if mode=='seed':
    assert jsonreq('/api/v1/auth/registration')['mode']=='closed'
    jsonreq('/api/v1/auth/register','POST',{'username':'gamma','password':password},{'X-Network-Mapper-Web':'1'},403)
    for i in (0,1): upload(alice,i)
    for _ in range(100):
        state=jsonreq('/api/v1/community/settings',headers=web(alice))
        if state.get('eligible'): break
        time.sleep(.1)
    assert state.get('eligible'), 'synthetic projection not ready'
    jsonreq('/api/v1/community/settings','PUT',{'action':'enable'},web(alice))
    alpha_state(alice,ids[:2],False)
elif mode=='mutate':
    upload(alice,2)
    request('/api/v1/trips/'+ids[1],'DELETE',json.dumps({'confirm':True}).encode(),
            {**web(alice),'Content-Type':'application/json'},204)
    jsonreq('/api/v1/map/preferences','PUT',{'indicator':'quality','missingStyle':'hatched'},web(alice))
    jsonreq('/api/v1/admin/registration','PUT',{'mode':'open'},web(alice))
    jsonreq('/api/v1/auth/register','POST',{'username':'gamma','password':password},{'X-Network-Mapper-Web':'1'},201)
    jsonreq('/api/v1/community/settings','PUT',{'action':'suspend'},web(alice))
    alpha_state(alice,[ids[0],ids[2]],True)
elif mode=='baseline': alpha_state(alice,ids[:2],False)
elif mode=='post': alpha_state(alice,[ids[0],ids[2]],True)
else: raise ValueError(mode)
print(json.dumps({'stage':mode,'version':version,'trips':2,'legacy':True,'consent':'suspended' if mode in ('mutate','post') else 'active'}))
'''


def command(*args, data=None, binary=False):
    result = subprocess.run(['docker', *args], input=data, stdout=subprocess.PIPE,
                            stderr=subprocess.PIPE, check=True)
    return result.stdout if binary else result.stdout.decode().strip()


def verify_snapshot(data, expected):
    if hashlib.sha256(data).hexdigest() != expected:
        raise ValueError('snapshot checksum mismatch')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--old-image', required=True)
    parser.add_argument('--new-image', required=True)
    parser.add_argument('--old-version', required=True)
    parser.add_argument('--new-version', required=True)
    args = parser.parse_args()
    suffix = uuid.uuid4().hex[:12]
    prefix = 'nm-terra-ops-' + suffix
    volumes = [prefix+'-active', prefix+'-restore']
    created, containers = [], []
    synthetic_password = b'Fixture-only-password-0121!\n'
    stamp = int(time.time()*1000)-24*60*60*1000
    app_name, side_name = prefix+'-app', prefix+'-sidecar'

    def run_ephemeral(volume, code, *, data=None, readonly=False, binary=False):
        mount = 'type=volume,source='+volume+',target=/data' + (',readonly' if readonly else '')
        return command('run','--rm','-i','--pull','never','--network','none','--mount',mount,
                       'python:3.14-alpine','python','-c',code,data=data,binary=binary)

    def start(image, volume, admin):
        env = ['-e','SERVER_ID=terra-isolated-0121','-e','NM_DATA_DIR=/data',
               '-e','NM_LISTEN=127.0.0.1:8080','-e','NM_INSECURE_LOOPBACK=1',
               '-e','BEARER_TOKEN=synthetic-legacy-0121','-e','NM_COMMUNITY_ADMIN_ACCOUNT_ID='+admin]
        command('run','-d','--pull','never','--name',app_name,'--network','none','--read-only','--cap-drop','ALL',
                '--user','65534:65534','--tmpfs','/tmp:rw,nosuid,nodev','--mount',
                'type=volume,source='+volume+',target=/data',*env,image)
        containers.append(app_name)
        command('run','-d','--pull','never','--name',side_name,'--network','container:'+app_name,
                '--read-only','--cap-drop','ALL','python:3.14-alpine','sleep','600')
        containers.append(side_name)

    def stop():
        for name in (side_name, app_name):
            if name in containers:
                command('rm','-f',name)
                containers.remove(name)

    def stage(name, version):
        output = command('exec','-i',side_name,'python','-',name,version,str(stamp),data=SIDECAR.encode())
        print(output, flush=True)

    def reject_bad_config(env, label):
        name = prefix+'-bad-config'
        options = []
        for key, value in env.items(): options += ['-e', key+'='+value]
        command('run','-d','--pull','never','--name',name,'--network','none','--read-only','--cap-drop','ALL',
                '--user','65534:65534','--tmpfs','/tmp:rw,nosuid,nodev','--mount',
                'type=volume,source='+volumes[0]+',target=/data',*options,args.old_image)
        containers.append(name)
        try:
            for _ in range(50):
                status=command('inspect','--format','{{.State.Running}} {{.State.ExitCode}}',name).split()
                if status[0]=='false': break
                time.sleep(.1)
            assert status[0]=='false' and int(status[1])!=0, 'invalid configuration accepted: '+label
        finally:
            command('rm','-f',name)
            containers.remove(name)

    try:
        for image in (args.old_image,args.new_image,'python:3.14-alpine'):
            command('image','inspect',image)
        for volume in volumes:
            command('volume','create',volume)
            created.append(volume)
            run_ephemeral(volume,"import os;os.chown('/data',65534,65534);os.chmod('/data',0o700)")
        for username in ('alpha','beta'):
            command('run','--rm','-i','--pull','never','--network','none','--user','65534:65534','-e','NM_DATA_DIR=/data',
                    '--mount','type=volume,source='+volumes[0]+',target=/data',args.old_image,
                    'create-user',username,data=synthetic_password)
        admin = run_ephemeral(volumes[0],"import sqlite3;d=sqlite3.connect('file:/data/network-mapper.sqlite?mode=ro&immutable=1',uri=True);print(d.execute(\"select id from accounts where username='alpha'\").fetchone()[0])",readonly=True)
        uuid.UUID(admin)
        defaults={'NM_DATA_DIR':'/data','SERVER_ID':'terra-negative','NM_LISTEN':'127.0.0.1:8080','NM_INSECURE_LOOPBACK':'1'}
        for change,label in [({'SERVER_ID':''},'missing server ID'),({'NM_LISTEN':'0.0.0.0:8080'},'non-loopback HTTP'),
                             ({'NM_INSECURE_LOOPBACK':'0'},'missing TLS'),({'BASE_PATH':'/../bad'},'invalid base path')]:
            reject_bad_config({**defaults,**change},label)
        start(args.old_image,volumes[0],admin); stage('seed',args.old_version)
        backup = run_ephemeral(volumes[0],"import sqlite3,sys; s=sqlite3.connect('file:/data/network-mapper.sqlite?mode=ro',uri=True);d=sqlite3.connect('/tmp/copy.sqlite');s.backup(d);assert d.execute('pragma integrity_check').fetchone()==('ok',);d.close();sys.stdout.buffer.write(open('/tmp/copy.sqlite','rb').read())",readonly=True,binary=True)
        backup_hash = hashlib.sha256(backup).hexdigest()
        assert backup.startswith(b'SQLite format 3\x00') and len(backup)>4096
        damaged = bytearray(backup)
        damaged[0] ^= 1
        try:
            verify_snapshot(damaged,backup_hash)
            raise AssertionError('corrupted snapshot accepted')
        except ValueError:
            pass
        run_ephemeral(volumes[1],"import os,sys;f=open('/data/network-mapper.sqlite','wb');f.write(sys.stdin.buffer.read());f.close();os.chown('/data/network-mapper.sqlite',65534,65534)",data=backup)
        restored = run_ephemeral(volumes[1],"import sys;sys.stdout.buffer.write(open('/data/network-mapper.sqlite','rb').read())",readonly=True,binary=True)
        verify_snapshot(restored,backup_hash)
        run_ephemeral(volumes[1],"import sqlite3;d=sqlite3.connect('file:/data/network-mapper.sqlite?mode=ro&immutable=1',uri=True);assert d.execute('pragma integrity_check').fetchone()==('ok',);assert not d.execute('pragma foreign_key_check').fetchall()",readonly=True)
        stop(); start(args.old_image,volumes[1],admin); stage('baseline',args.old_version)
        stop(); start(args.new_image,volumes[0],admin); stage('mutate',args.new_version)
        stop(); start(args.old_image,volumes[0],admin); stage('post',args.old_version)
        stop(); start(args.new_image,volumes[0],admin); stage('post',args.new_version)
        print('PASS isolated fresh start, invalid configurations, SQLite recovery, prior image with later writes, re-upgrade and legacy API',flush=True)
    finally:
        stop()
        for volume in reversed(created): command('volume','rm',volume)


if __name__ == '__main__':
    try:
        main()
    except subprocess.CalledProcessError as error:
        print('Isolated Docker command failed:',error.stderr.decode(errors='replace')[-2000:],file=sys.stderr)
        raise
