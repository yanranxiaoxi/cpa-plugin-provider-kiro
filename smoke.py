"""Run from the plugin root with CPA_BIN set; use disposable data and loopback services."""
import http.server, json, os, secrets, socket, struct, subprocess, tempfile, threading, time, urllib.request, urllib.error, zlib
from pathlib import Path

def frame(kind, data):
    h=b''
    for key,val in [(b':message-type',b'event'),(b':event-type',kind.encode())]:
        h+=bytes([len(key)])+key+struct.pack('>BH',7,len(val))+val
    payload=json.dumps(data).encode()
    msg=struct.pack('>II',16+len(h)+len(payload),len(h))
    msg+=struct.pack('>I',zlib.crc32(msg))+h+payload
    return msg+struct.pack('>I',zlib.crc32(msg))

release=threading.Event()
rotations=[]
class Fixture(http.server.BaseHTTPRequestHandler):
    def log_message(self,*args):pass
    def reply(self,data):
        self.send_response(200);self.send_header('Content-Type','application/json');self.end_headers();self.wfile.write(json.dumps(data).encode())
    def do_GET(self):
        if 'getUsageLimits' in self.path:
            return self.reply({'userInfo':{'userId':'demo','email':'mock@example.org'},'subscriptionInfo':{'subscriptionTitle':'Kiro Test'},'usageBreakdownList':[{'resourceType':'CREDIT','usageLimit':50,'currentUsage':3}]})
        if 'availablemodels' in self.path.lower():
            return self.reply({'models':[{'modelId':'kiro-demo','modelName':'Test','supportedInputTypes':['TEXT','IMAGE'],'tokenLimits':{'maxInputTokens':200000}}]})
        self.send_error(404)
    def do_POST(self):
        body=json.loads(self.rfile.read(int(self.headers['content-length'])))
        if self.path=='/client/register':
            assert body['clientName']=='CPA Kiro Provider'
            return self.reply({'clientId':'demo','clientSecret':'mock-secret','clientSecretExpiresAt':int(time.time())+86400})
        if self.path=='/device_authorization':
            return self.reply({'verificationUriComplete':'https://us-east-1.signin.aws/platform/login?user_code=TEST-ONLY','userCode':'TEST-ONLY','deviceCode':'fake','interval':1,'expiresIn':60})
        if self.path=='/token':
            if 'refreshToken' in body:
                assert body['refreshToken']=='r'+str(len(rotations));rotations.append(True)
            i=len(rotations);return self.reply({'accessToken':'a'+str(i),'refreshToken':'r'+str(i),'expiresIn':8 if i<2 else 3600})
        if self.path=='/listAvailableProfiles':return self.reply({'profiles':[{'arn':'arn:aws:codewhisperer:us-east-1:123456789012:profile/demo'}]})
        assert self.path=='/generateAssistantResponse' and self.headers['Authorization']=='Bearer a4'
        assert body['conversationState']['currentMessage']['userInputMessage']['modelId']=='kiro-demo'
        self.send_response(200);self.send_header('Content-Type','application/vnd.amazon.eventstream');self.end_headers()
        self.wfile.write(frame('assistantResponseEvent',{'content':'early'}));self.wfile.flush();assert release.wait(10)
        self.wfile.write(frame('assistantResponseEvent',{'content':'late'})+frame('meteringEvent',{'usage':0.3,'unit':'credit'})+frame('metadataEvent',{'stopReason':'END_TURN','tokenUsage':{'uncachedInputTokens':4,'outputTokens':2}}))

def run(entry):
    rotations.clear()
    with tempfile.TemporaryDirectory() as tmp,http.server.ThreadingHTTPServer(('127.0.0.1',0),Fixture) as server:
        threading.Thread(target=server.serve_forever,daemon=True).start()
        root=Path(tmp);(root/'auth').mkdir();(root/'plugins').mkdir()
        src=Path('plugin.go').resolve();mock=root/'mock.go'
        text=src.read_text().replace('"net/http"','"net/http"\n "net/url"')
        marker='return object{"host_callback_id":'
        assert marker in text
        mock.write_text(text.replace(marker,'u, _ := url.Parse(target);target="http://127.0.0.1:'+str(server.server_port)+'"+u.RequestURI();'+marker))
        overlay=root/'overlay.json';overlay.write_text(json.dumps({'Replace':{str(src):str(mock)}}))
        subprocess.run(['go','build','-trimpath','-overlay',str(overlay),'-buildmode=c-shared','-o',str(root/'plugins/provider-kiro.so'),'.'],check=True)
        with socket.socket() as s:s.bind(('127.0.0.1',0));port=s.getsockname()[1]
        admin=secrets.token_hex(20)
        (root/'config.yaml').write_text(f'''server:
  host: 127.0.0.1
  port: {port}
access:
  api-keys: [test-local]
management:
  secret-key: "{admin}"
  disable-control-panel: true
oauth:
  auth-dir: {root}/auth
plugins:
  enabled: true
  dir: {root}/plugins
  configs:
    provider-kiro:
      enabled: true
      idc_start_url: https://test.awsapps.com/start
      idc_region: us-east-1
''')
        p=subprocess.Popen([os.environ['CPA_BIN'],'--config',str(root/'config.yaml')],cwd=tmp,env={'PATH':'/nonexistent','HOME':tmp},stdout=subprocess.DEVNULL)
        def call(path,body=None):
            h={'Authorization':'Bearer '+(admin if path.startswith('v8/') else 'test-local'),'Content-Type':'application/json'}
            if path.endswith('messages'):h['anthropic-version']='2023-06-01'
            try:return urllib.request.urlopen(urllib.request.Request(f'http://127.0.0.1:{port}/'+path,json.dumps(body).encode() if body else None,h),timeout=8)
            except urllib.error.HTTPError as e:raise RuntimeError(e.code,e.read()[:260]) from None
        def manage(path,body=None):
            with call('v8/management/'+path,body) as r:return json.load(r)
        try:
            for _ in range(60):
                try:start=manage('oauth/auth-url?provider='+entry);break
                except urllib.error.URLError:time.sleep(.15)
            else:raise RuntimeError('CPA startup')
            assert 'TEST-ONLY' in start['url']
            for _ in range(20):
                state=manage('oauth/status?state='+start['state']);
                if state['status']!='wait':break
                time.sleep(.2)
            assert state['status']=='ok',state
            print(entry,'OAuth OK',flush=True)
            for _ in range(100):
                if len(rotations)>=2:break
                time.sleep(.16)
            assert len(rotations)==2,rotations
            file=next((root/'auth').glob('*.json'))
            for i,body in enumerate([{'all':True},{'name':file.name}]):
                res=manage('credentials/refresh',body);assert res.get('ok');saved=json.loads(file.read_text());assert saved['refresh_token']=='r'+str(i+3) and saved['oauth_provider']==entry
            print(entry,'two scheduled + bulk + individual renewals OK')
            files=manage('credentials')['files'];idx=files[0]['auth_index'];quota=manage('plugins/provider-kiro/quota',{'auth_index':idx});assert 'credit_remaining' in str(quota) and '47' in str(quota),quota
            with call('v1/models') as r:assert b'kiro-demo' in r.read()
            for path in ['chat/completions','responses','messages']:
                for stream in [True,False]:
                    data={'model':'kiro-demo','stream':stream}
                    if path=='responses':data['input']='hello'
                    else:data.update(messages=[{'role':'user','content':'hello'}],max_tokens=64)
                    if stream:release.clear()
                    else:release.set()
                    with call('v1/'+path,data) as r:
                        if stream:
                            for line in r:
                                if b'early' in line:break
                            else:raise AssertionError('no early chunk')
                            release.set();assert b'late' in r.read()
                        else:assert b'earlylate' in r.read()
                    print(entry,path,stream,'OK',flush=True)
        finally:
            release.set();p.terminate();p.wait(timeout=10);server.shutdown()
for entry in ('kiro','kiro-idc'):run(entry)
