"""Offline arm64 Linux browser control and disconnect. Run beside app-linux."""
from pathlib import Path
import subprocess as sp
import time

browser_image = 'mcr.microsoft.com/playwright@sha256:0dbd754198e27995355163ddb7e4e0d727eb841eade98df3432cd4daea772e91'
ubuntu = 'sha256:d66b366dac61b575bee2aef07e9c26e8070096fbe84a3d4d3eb0da069b5d76db'
chrome = '/ms-playwright/chromium-1194/chrome-linux/chrome'
base = 'http://127.0.0.1:18765'
common = ['--pull=never', '--read-only', '--cap-drop=ALL', '--user=1000:1000',
          '--security-opt=no-new-privileges', '--tmpfs=/tmp:rw,noexec,nosuid,size=192m',
          '--pids-limit=256', '--memory=1g', '--env=HOME=/tmp']

def docker(*args):
    return sp.check_output(['docker', *args], text=True, stderr=sp.STDOUT, timeout=15).strip()

def trial(disconnect):
    print('disconnect:', disconnect, flush=True)
    app = Path('app-linux').resolve(strict=True)
    server = docker('run','-d',*common,'--network=none','-v',f'{app}:/app:ro',
                    '-e','ADDR=127.0.0.1:18765','-e','DB=/tmp/linux.db','-e','RECEIPTDIR=/tmp',ubuntu,
                    'sh','-ec','umask 077; exec /app')
    browser = None
    def until(event, seconds):
        deadline = time.monotonic() + seconds
        while time.monotonic() < deadline:
            if event in docker('logs',server):
                return
            time.sleep(.05)
        raise RuntimeError('missing ' + event)
    def status():
        return docker('exec',server,'/app','client','GET',base+'/status?id=browser-job')
    try:
        until('LISTEN', 5)
        print(docker('exec',server,'sh','-ec','uname -smr; grep PRETTY /etc/os-release; sha256sum /app; ls /sys/class/net'))
        browser = docker('run','-d',*common,'--network=container:'+server,'--shm-size=256m',
                         '--entrypoint='+chrome,browser_image,'--headless=new','--no-sandbox',
                         '--no-first-run','--disable-background-networking','--disable-component-update',
                         '--disable-sync','--user-data-dir=/tmp/profile',base+'/browser')
        until('APPROVED id=browser-job', 15)
        print(docker('exec',browser,'sh','-ec',f'uname -smr; grep PRETTY /etc/os-release; {chrome} --version; readlink /proc/1/exe; ls /sys/class/net'))
        active = status()
        print('during:', active)
        assert active == 'id=browser-job state=approved receipt='
        print('active worker:',docker('exec',server,'sh','-ec',
            '''test ! -e /tmp/browser-job.receipt; for c in /proc/[0-9]*/cmdline; do tr '\\000' ' ' < "$c"; echo; done | grep '^/app fake-operation browser-job ' '''))
        if disconnect:
            docker('kill',browser)
            result = docker('wait',browser)
            print('browser exit:',result)
            assert result == '137'
            until('CLIENT_DISCONNECTED id=browser-job', 3)
            assert status() == active
        until('RECEIPT id=browser-job', 9)
        logs = docker('logs',server)
        assert logs.count('APPROVED id=browser-job') == logs.count('RECEIPT id=browser-job') == 1
        assert logs.count('CLIENT_DISCONNECTED') == int(disconnect)
        if disconnect:
            assert logs.index('APPROVED') < logs.index('CLIENT_DISCONNECTED') < logs.index('RECEIPT')
        else:
            assert docker('inspect','-f','{{.State.Running}}',browser) == 'true'
            print('browser still running at completion')
        receipt = docker('exec',server,'head','-1','/tmp/browser-job.receipt')
        print('worker file:',receipt)
        assert receipt == 'fake-receipt-browser-job'
        for _ in range(2):
            row = status()
            print('reattach:',row)
            assert row == 'id=browser-job state=completed receipt=' + receipt
    finally:
        try:
            print(docker('logs',server),flush=True)
            if browser and 'APPROVED' not in docker('logs',server):
                print(docker('logs',browser)[:1200])
        finally:
            docker('rm','-f',*([browser] if browser else []),server)

if __name__ == '__main__':
    if not __debug__:
        raise RuntimeError('assertions required')
    trial(False)
    trial(True)
