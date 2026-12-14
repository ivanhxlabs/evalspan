import os,subprocess,time,signal,pty,select,urllib.request
D=os.path.dirname(os.path.abspath(__file__));os.chdir(D)
def log(*a):print(*a,flush=True)
def cmd(*a):return subprocess.check_output(a,stderr=subprocess.STDOUT,text=True).strip()
def waitfor(f,limit=8):
 for _ in range(limit*10):
  if f():return True
  time.sleep(.1)
 return False
def terminal(args,approved):
 pid,fd=pty.fork()
 if pid==0:os.execvp(args[0],args)
 data=b'';end=time.time()+8
 while time.time()<end and b'TERMINAL_WAITING_APPROVAL_REQUEST' not in data:
  if select.select([fd],[],[],.2)[0]:
   try:data+=os.read(fd,4096)
   except OSError:break
 log('PTY output',repr(data)); assert b'TERMINAL_WAITING_APPROVAL_REQUEST' in data
 assert waitfor(approved), 'approval not observed while terminal waiting'
 log('APPROVAL OBSERVED BEFORE HANGUP');os.close(fd)
 if not waitfor(lambda: os.waitid(os.P_PID,pid,os.WEXITED|os.WNOHANG|os.WNOWAIT) is not None,5):
  log('PTY client still alive; forcing cleanup');os.kill(pid,signal.SIGKILL)
 _,st=os.waitpid(pid,0);log('PTY process status',st,'signal',os.WTERMSIG(st) if os.WIFSIGNALED(st) else None,'exit',os.WEXITSTATUS(st) if os.WIFEXITED(st) else None)
def get(url):return urllib.request.urlopen(url,timeout=2).read().decode().strip()
server=None; container=None
try:
 for f in ('terminal-hup.txt','terminal-job.receipt','terminal-mac.db','terminal-mac.log'):
  try:os.remove(f)
  except FileNotFoundError:pass
 os.environ['RECEIPTDIR']=D
 env=dict(os.environ,DB=D+'/terminal-mac.db',ADDR='127.0.0.1:18765')
 server=subprocess.Popen([D+'/app-mac'],env=env,stdout=open('terminal-mac.log','w'),stderr=subprocess.STDOUT)
 assert waitfor(lambda:os.path.exists('terminal-mac.log') and 'LISTEN' in open('terminal-mac.log').read())
 log('MAC server pid',server.pid)
 terminal([D+'/app-mac','terminal'],lambda:'APPROVED id=terminal-job' in open('terminal-mac.log').read())
 log('MAC HUP marker:',open('terminal-hup.txt').read() if os.path.exists('terminal-hup.txt') else 'absent')
 assert waitfor(lambda:os.path.exists('terminal-job.receipt'),10);time.sleep(.4)
 log('MAC independent receipt:',open('terminal-job.receipt').read().strip())
 for _ in range(2):log('MAC reattach:',get('http://127.0.0.1:18765/status?id=terminal-job'))
 log('MAC server log:\n'+open('terminal-mac.log').read())
 server.terminate();server.wait();server=None
 container=cmd('docker','run','-d','--pull=never','--network','none','--read-only','--tmpfs','/tmp:rw,noexec,nosuid,size=32m','-v',D+':/fixture:ro','-e','DB=/tmp/linux.db','-e','ADDR=127.0.0.1:18765','-e','RECEIPTDIR=/tmp','ubuntu:26.04','/fixture/app-linux')
 log('LINUX container',container,'arch',cmd('docker','exec',container,'uname','-m'))
 log('LINUX browser inventory:\n'+cmd('docker','exec',container,'sh','-c',"for n in chromium chromium-browser google-chrome google-chrome-stable firefox playwright; do command -v \"$n\" || echo \"$n: not in PATH\"; done; for d in /usr/bin /opt /root/.cache/ms-playwright /ms-playwright; do if [ -d \"$d\" ]; then echo \"CHECK $d\"; find \"$d\" -maxdepth 3 -type f \\( -iname '*chrom*' -o -iname '*firefox*' -o -iname '*playwright*' \\) -print; else echo \"ABSENT $d\"; fi; done"))
 terminal(['docker','exec','-it',container,'/fixture/app-linux','terminal'],lambda:'APPROVED id=terminal-job' in cmd('docker','logs',container))
 time.sleep(1)
 log('LINUX guest HUP marker:',cmd('docker','exec',container,'sh','-c','if [ -f /tmp/terminal-hup.txt ]; then cat /tmp/terminal-hup.txt; else echo absent; fi'))
 time.sleep(5)
 log('LINUX independent receipt:',cmd('docker','exec',container,'cat','/tmp/terminal-job.receipt'))
 for _ in range(2):log('LINUX reattach:',cmd('docker','exec',container,'/fixture/app-linux','client','GET','http://127.0.0.1:18765/status?id=terminal-job'))
 log('LINUX server log:\n'+cmd('docker','logs',container))
finally:
 if server and server.poll() is None:server.terminate();server.wait()
 if container:subprocess.run(['docker','rm','-f',container],stdout=subprocess.DEVNULL)
 log('CLEANUP server stopped, container removed')
