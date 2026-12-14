import os,sys,subprocess,time,signal,pty,select,urllib.request,shutil
D=os.path.dirname(os.path.abspath(__file__)); os.chdir(D)
def out(*a): print(*a,flush=True)
def cmd(*a,**kw): return subprocess.check_output(a,text=True,stderr=subprocess.STDOUT,**kw).strip()
def status(port,id): return urllib.request.urlopen('http://127.0.0.1:%s/status?id=%s'%(port,id),timeout=2).read().decode().strip()
def terminal(args):
 pid,fd=pty.fork()
 if pid==0: os.execvp(args[0],args)
 ready=b''; end=time.time()+8
 while time.time()<end and b'TERMINAL_WAITING' not in ready:
  if select.select([fd],[],[],.5)[0]:
   try: ready+=os.read(fd,4096)
   except OSError: break
 out('PTY output:',repr(ready)); os.close(fd)
 for i in range(50):
  p,st=os.waitpid(pid,os.WNOHANG)
  if p: out('PTY controller exit waitstatus:',st,'signal:',os.WTERMSIG(st) if os.WIFSIGNALED(st) else None,'exit:',os.WEXITSTATUS(st) if os.WIFEXITED(st) else None); return
  time.sleep(.1)
 out('PTY controller still alive after hangup'); os.kill(pid,signal.SIGKILL);os.waitpid(pid,0)
def waitlog(path,text):
 for _ in range(100):
  if os.path.exists(path) and text in open(path).read(): return True
  time.sleep(.1)
 return False
server=None; chrome=None; container=None
try:
 for f in ('mac.db','mac.log','linux.db','linux.log'):
  try:os.remove(f)
  except FileNotFoundError:pass
 env=dict(os.environ,DB=D+'/mac.db',ADDR='127.0.0.1:18765',RECEIPTDIR=D)
 server=subprocess.Popen([D+'/app-mac'],env=env,stdout=open('mac.log','w'),stderr=subprocess.STDOUT)
 assert waitlog('mac.log','LISTEN')
 out('MAC server pid',server.pid);terminal([D+'/app-mac','terminal']);out('MAC server after PTY hangup poll=',server.poll())
 chrome=subprocess.Popen(['/Applications/Google Chrome.app/Contents/MacOS/Google Chrome','--headless=new','--no-first-run','--no-default-browser-check','--disable-background-networking','--disable-component-update','--disable-sync','--disable-features=OptimizationHints,MediaRouter','--proxy-server=http://127.0.0.1:9','--proxy-bypass-list=localhost;127.0.0.1','--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1','--user-data-dir='+D+'/profile','http://127.0.0.1:18765/browser'],stdout=open('chrome.log','w'),stderr=subprocess.STDOUT,start_new_session=True)
 out('MAC Chrome pid',chrome.pid);assert waitlog('mac.log','APPROVED');out('MAC during work:',status(18765,'browser-job'));os.killpg(chrome.pid,signal.SIGKILL);chrome.wait();out('MAC Chrome killed returncode',chrome.returncode);assert waitlog('mac.log','CLIENT_DISCONNECTED');assert waitlog('mac.log','RECEIPT');out('MAC independent operation receipt file:',open('browser-job.receipt').read().strip());out('MAC reattach:',status(18765,'browser-job'));out('MAC reattach again:',status(18765,'browser-job'));out('MAC log:\n'+open('mac.log').read())
 container=cmd('docker','run','-d','--pull=never','--network','none','--read-only','--tmpfs','/tmp:rw,noexec,nosuid,size=32m','-v',D+':/fixture:ro','-e','DB=/tmp/linux.db','-e','ADDR=127.0.0.1:18765','-e','RECEIPTDIR=/tmp','ubuntu:26.04','/fixture/app-linux')
 out('LINUX container',container);time.sleep(1);out('LINUX architecture:',cmd('docker','exec',container,'uname','-m'))
 terminal(['docker','exec','-it',container,'/fixture/app-linux','terminal']);out('LINUX server running after host PTY hangup:',cmd('docker','inspect','-f','{{.State.Running}}',container))
 out('LINUX protocol-only fake client:')
 out(cmd('docker','exec',container,'sh','-c',"/fixture/app-linux client POST 'http://127.0.0.1:18765/approve?id=linux-job' & p=$!; sleep 1; /fixture/app-linux client GET 'http://127.0.0.1:18765/status?id=linux-job'; kill $p; wait $p || :; sleep 6; /fixture/app-linux client GET 'http://127.0.0.1:18765/status?id=linux-job'; /fixture/app-linux client GET 'http://127.0.0.1:18765/status?id=linux-job'"))
 out('LINUX independent operation receipt file:',cmd('docker','exec',container,'cat','/tmp/linux-job.receipt'));out('LINUX log:\n'+cmd('docker','logs',container))
finally:
 if chrome and chrome.poll() is None: os.killpg(chrome.pid,signal.SIGKILL);chrome.wait()
 if server and server.poll() is None:server.terminate();server.wait()
 if container: subprocess.run(['docker','rm','-f',container],stdout=subprocess.DEVNULL)
 shutil.rmtree(D+'/profile',ignore_errors=True)
 out('cleanup: server stopped, Chrome process group killed, container removed, private Chrome profile deleted')
