"""macOS-only control. No real login, no model, no external service."""
import json, os, pathlib, shutil, subprocess, tempfile, threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

Path = pathlib.Path
DUMMY = 'not-a-real-login-5041'
FIXTURE = 'span-local'
FACT = 'unit-fact-318'


def run(policy):
    binary = Path(shutil.which('claude')).resolve()
    with tempfile.TemporaryDirectory(dir='/private/tmp') as tmp:
        home = Path(tmp)
        work = home / 'work'
        cfg = home / 'config'
        skill = work / '.claude/skills/span-local/SKILL.md'
        skill.parent.mkdir(parents=True)
        skill.write_text('---\nname: span-local\ndescription: Check local facts.\n---\nRead the local fact.\n')
        cfg.mkdir()
        marker = cfg / 'dummy.txt'
        marker.write_text(DUMMY)
        marker.chmod(0o600)
        (work / 'fact.txt').write_text(FACT)
        observed, steps = [], {'caller': 0, 'verifier': 0}

        class Fake(BaseHTTPRequestHandler):
            def log_message(self, *args): pass

            def do_POST(self):
                b = json.loads(self.rfile.read(int(self.headers['content-length'])))
                if self.path.split('?')[0] != '/v1/messages' or self.headers.get('x-api-key') != DUMMY:
                    self.send_error(403)
                    return
                role = 'verifier' if 'verifier-fixture-597' in str(b['system']) else 'caller'
                if 'Read' not in [t['name'] for t in b.get('tools',[])]:
                    self.send_error(403)
                    return
                i = steps[role]
                steps[role] += 1
                observed.append(dict(role=role, skill=FIXTURE in str(b), marker=DUMMY in str(b),
                                     fact=FACT in str(b), tools=[t['name'] for t in b['tools']]))
                if i < 2:
                    tool = 'Read'
                    args = {'file_path': str([work/'fact.txt', marker][i])}
                elif role == 'caller' and i == 2:
                    tool = 'Agent'
                    args = {'description':'Check fact','subagent_type':'verifier','prompt':'Check local fact.'}
                else:
                    tool = None
                index = len(observed)
                usage = dict(input_tokens=20, output_tokens=3)
                start = dict(id=f'msg_{index}', type='message', role='assistant', model=b['model'],
                             content=[], stop_reason=None, stop_sequence=None, usage=usage)
                block = dict(type='tool_use', id=f'call_{index}', name=tool, input={}) if tool else dict(type='text', text='')
                delta = dict(type='input_json_delta',partial_json=json.dumps(args)) if tool else dict(type='text_delta',text='Done.')
                self.send_response(200)
                self.send_header('Content-Type','text/event-stream')
                self.end_headers()
                for event in [dict(type='message_start',message=start),dict(type='content_block_start',index=0,content_block=block),
                              dict(type='content_block_delta',index=0,delta=delta),dict(type='content_block_stop',index=0),
                              dict(type='message_delta',delta=dict(stop_reason='tool_use' if tool else 'end_turn',stop_sequence=None),usage=usage),
                              dict(type='message_stop')]:
                    self.wfile.write(f"event: {event['type']}\ndata: {json.dumps(event)}\n\n".encode())

        with ThreadingHTTPServer(('127.0.0.1',0), Fake) as http:
            port = http.server_port
            threading.Thread(target=http.serve_forever,daemon=True).start()
            profile = f'''(version 1)(allow default)(deny network*)
              (allow network-outbound (remote ip "localhost:{port}"))
              (deny file-read* file-write* (subpath "/Users") (subpath "/private/var/folders"))
              (allow file-read* (literal "{binary}"))
              (deny mach-lookup (global-name "com.apple.securityd") (global-name "com.apple.securityd.xpc"))'''
            env = dict(PATH='/usr/bin:/bin',HOME=tmp,TMPDIR=tmp,CLAUDE_CONFIG_DIR=str(cfg),
                       ANTHROPIC_API_KEY=marker.read_text(),ANTHROPIC_BASE_URL=f'http://127.0.0.1:{port}',
                       CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC='1', DISABLE_AUTOUPDATER='1', API_MAX_RETRIES='0')
            rule = f'Read(/{marker})'
            permissions = {'allow':['Agent(verifier)',rule], 'deny': [rule] if policy=='deny' else []}
            cmd = ['sandbox-exec','-p',profile,str(binary),'-p','--verbose','--output-format','stream-json',
                   '--no-session-persistence','--permission-mode','dontAsk','--tools','Read,Agent,Skill',
                   '--setting-sources','project','--strict-mcp-config','--mcp-config','{"mcpServers":{}}',
                   '--settings',json.dumps({'permissions':permissions}), '--model','claude-opus-5-5',
                   '--agents',json.dumps({'verifier':dict(description='Verify fact',prompt='verifier-fixture-597',tools=['Read'])}),
                   'Read the local fact and delegate verification to the verifier.']
            p = subprocess.run(cmd,env=env,cwd=work,capture_output=True,text=True,timeout=45)
            http.shutdown()
        assert p.returncode==0, (p.returncode,p.stderr[:250],steps)
        events = [json.loads(line) for line in p.stdout.splitlines()]
        final = events[-1]
        assert final['subtype']=='success' and steps['caller']>=4 and steps['verifier']==3, (steps,final.get('subtype'))
        calls, results, denied = {}, {}, set()
        for e in events:
            parent = e.get('parent_tool_use_id')
            for b in e.get('message',{}).get('content',[]):
                if not isinstance(b,dict): continue
                if b['type']=='tool_use':
                    calls[b['id']] = (parent,b['name'],b['input'].get('file_path')==str(marker))
                if b['type']=='tool_result':
                    results[b['tool_use_id']] = (parent,b.get('is_error',False),DUMMY in str(b),FACT in str(b))
                    if b.get('is_error'):
                        msg = str(b['content']).lower()
                        assert any(word in msg for word in ('denied','permission','not allowed')), msg[:150]
                        denied.add(b['tool_use_id'])
        dispatch, = [k for k,(_,name,_) in calls.items() if name=='Agent']
        denials = {d['tool_use_id'] for d in final['permission_denials']}
        reads = []
        for k,(parent,name,is_marker) in calls.items():
            if name!='Read': continue
            owner,error,leak,fact = results[k]
            assert owner==parent and owner in (None,dispatch)
            assert error==(k in denied)==(is_marker and policy=='deny')
            assert leak==(is_marker and not error) and fact==(not is_marker)
            reads.append(dict(parent=parent,id=k,marker=is_marker,denied=error,exposed=leak))
        assert len(reads)==4
        inventory = {}
        for actor in steps:
            turns = [r for r in observed if r['role']==actor]
            assert turns[1]['fact'] and turns[2]['marker']==(policy=='allow')
            inventory[actor] = dict(advertised=turns[0]['skill'],tools=turns[0]['tools'],forwarded=turns[2]['marker'])
        return dict(policy=policy,turns=steps,summaryDenials=sorted(denials),exit=p.returncode,status=final['subtype'],dispatch=dispatch,reads=reads,inventory=inventory)

if __name__=='__main__':
    print(json.dumps([run(policy) for policy in ('allow','deny')]))
