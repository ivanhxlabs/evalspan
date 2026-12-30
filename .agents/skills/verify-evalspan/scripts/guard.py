#!/usr/bin/env python3
"""Validate fake-model metadata before enabling a harness or touching its resources."""
import json
import os
import re
import subprocess
import sys

run, action = sys.argv[1:]
base = os.path.join(run, 'fake-model')

def fail(message):
    sys.exit('verify: ' + message)

if os.path.islink(base) or not os.path.isdir(base) or os.stat(base).st_uid != os.getuid():
    fail('unsafe fake-model directory')

def owned_file(path):
    if os.path.islink(path) or not os.path.isfile(path) or os.stat(path).st_uid != os.getuid():
        fail('unsafe or missing fake-model file: ' + path)

def unique_fields(pairs):
    fields = dict(pairs)
    if len(fields) != len(pairs):
        raise ValueError('duplicate readiness field')
    return fields

def process(allow_gone=False):
    path = os.path.join(base, 'pid')
    owned_file(path)
    pid = open(path).read().strip()
    if not re.fullmatch(r'[1-9][0-9]*', pid):
        fail('invalid fake-model PID')
    result = subprocess.run(['/bin/ps', '-ww', '-p', pid, '-o', 'uid=', '-o', 'command='], capture_output=True, text=True)
    expected = run + '/bin/fake-model --ca ' + base + '/ca.pem --log ' + run + '/evidence/fake-model.log --ready ' + base + '/ready'
    line = result.stdout.strip()
    if allow_gone and result.returncode and not line:
        # No process has this number any more, so there is nothing to signal.
        return ''
    match = re.match(r'^(\d+)\s+(.*)$', line)
    if result.returncode or not match or int(match[1]) != os.getuid() or not (match[2] == expected or match[2].startswith(expected + ' ')):
        fail('fake-model PID does not identify this run\'s service; refusing to signal or enable a harness')
    return pid

if action == 'pid':
    print(process(allow_gone=True))
elif action == 'tmp':
    path = os.path.join(base, 'tmpdir')
    owned_file(path)
    tmp = open(path).read().strip()
    if not re.fullmatch(r'/tmp/t\.[A-Za-z0-9]{6}', tmp) or os.path.islink(tmp) or not os.path.isdir(tmp) or os.stat(tmp).st_uid != os.getuid():
        fail('unsafe fake-model temporary directory; refusing cleanup')
    marker = tmp + '/.verify-run'
    owned_file(marker)
    if open(marker).read() != run + '\n':
        fail('temporary directory does not belong to this run; refusing cleanup')
    print(tmp)
elif action in ('ready', 'spy', 'compat-spy', 'codex-spy', 'pi-check-spy'):
    process()
    ready = base + '/ready'
    owned_file(ready)
    try:
        with open(ready) as f:
            data = json.load(f, object_pairs_hook=unique_fields)
        if not isinstance(data, dict):
            raise ValueError()
        for key in ('proxy', 'ca', 'accessToken', 'refreshToken'):
            if not isinstance(data.get(key), str) or not data[key].strip() or any(ord(c) < 32 for c in data[key]):
                raise ValueError()
        if not isinstance(data.get('hosts'), list) or not data['hosts'] or not all(isinstance(x, str) and x for x in data['hosts']):
            raise ValueError()
        if not re.fullmatch(r'sk-ant-oat01-fake-access-[0-9]+', data['accessToken']) or not re.fullmatch(r'sk-ant-ort01-fake-refresh-[0-9]+', data['refreshToken']):
            raise ValueError()
        proxy = re.fullmatch(r'http://127\.0\.0\.1:([1-9][0-9]{0,4})', data['proxy'])
        if not proxy or int(proxy[1]) > 65535:
            raise ValueError()
        if data['ca'] != base + '/ca.pem':
            raise ValueError()
    except (ValueError, OSError):
        # Unreadable or malformed readiness must stop the shell without
        # printing any credential fields or exporting a partial environment.
        fail('invalid fake-model ready JSON, credentials, CA path or loopback HTTP proxy')
    owned_file(data['ca'])
    if subprocess.run(['/usr/bin/openssl', 'x509', '-in', data['ca'], '-noout'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode:
        fail('invalid fake-model CA certificate')
    if action == 'codex-spy':
        loopback = lambda v: all(h.strip() in ('127.0.0.1', 'localhost') for h in v.split(','))
        proxy_url = os.getenv('HTTPS_PROXY', '')
        check_proxy = re.fullmatch(r'http://127\.0\.0\.1:([1-9][0-9]{0,4})', proxy_url)
        check = (
            os.getenv('OPENAI_API_KEY', '').startswith('launch-check-')
            and check_proxy is not None
            and int(check_proxy[1]) <= 65535
            and os.getenv('CODEX_REFRESH_TOKEN_URL_OVERRIDE') == proxy_url + '/oauth/token'
            and os.getenv('HTTP_PROXY') == proxy_url
            and os.getenv('https_proxy') == proxy_url
            and os.getenv('http_proxy') == proxy_url
            and loopback(os.getenv('NO_PROXY', ''))
            and loopback(os.getenv('no_proxy', '127.0.0.1'))
        )
        expected_proxy = proxy_url if check else data['proxy']
        if os.getenv('HTTPS_PROXY') != expected_proxy or os.getenv('CODEX_CA_CERTIFICATE') != data['ca']:
            fail('unsafe Codex environment')
        allowed_routing = ('OPENAI_API_KEY', 'CODEX_REFRESH_TOKEN_URL_OVERRIDE') if check else ()
        for name, value in os.environ.items():
            key = name.upper()
            if value and key in ('OPENAI_API_KEY', 'CODEX_API_KEY', 'OPENAI_BASE_URL', 'CODEX_REFRESH_TOKEN_URL_OVERRIDE') and key not in allowed_routing:
                fail('unsafe Codex routing variable: ' + name)
            if key in ('HTTP_PROXY', 'HTTPS_PROXY', 'ALL_PROXY') and value != expected_proxy:
                fail('conflicting Codex proxy: ' + name)
            if key == 'NO_PROXY' and value and any(h.strip() not in ('127.0.0.1', 'localhost') for h in value.split(',')):
                fail('unsafe Codex NO_PROXY: ' + value)
    elif action in ('spy', 'compat-spy', 'pi-check-spy'):
        proxy_url = data['proxy']
        if action == 'compat-spy':
            proxy_url = os.getenv('HTTPS_PROXY', '')
            match = re.fullmatch(r'http://127\.0\.0\.1:([1-9][0-9]{0,4})', proxy_url)
            if not match or int(match[1]) > 65535:
                fail('compatibility probe requires a loopback proxy')
            tmp_file = base + '/tmpdir'
            owned_file(tmp_file)
            tmp = os.path.realpath(open(tmp_file).read().strip())
            ca = os.getenv('NODE_EXTRA_CA_CERTS', '')
            owned_file(ca)
            if not re.fullmatch(re.escape(tmp) + r'/ac-[0-9]+/ca-[a-z0-9-]+\.pem', os.path.realpath(ca)):
                fail('compatibility CA is not in this run’s scratch folder')
            if subprocess.run(['/usr/bin/openssl', 'x509', '-in', ca, '-noout'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode:
                fail('invalid compatibility CA')
        elif os.getenv('HTTPS_PROXY') != proxy_url or os.getenv('NODE_EXTRA_CA_CERTS') != data['ca']:
            fail('unsafe harness environment')
        # EvalSpan's launch check points Claude Code at its own loopback fake
        # model with a throwaway key; nothing else may route it elsewhere.
        loopback = lambda v: all(h.strip() in ('127.0.0.1', 'localhost') for h in v.split(','))
        check = os.getenv('ANTHROPIC_API_KEY', '').startswith('launch-check-') and re.fullmatch(r'http://127\.0\.0\.1:[1-9][0-9]{0,4}', os.getenv('ANTHROPIC_BASE_URL', '')) and loopback(os.getenv('NO_PROXY', '')) and loopback(os.getenv('no_proxy', '127.0.0.1'))
        allowed = ('ANTHROPIC_BASE_URL', 'ANTHROPIC_API_KEY', 'NO_PROXY') if check and action == 'spy' else ()
        for name, value in os.environ.items():
            key = name.upper()
            if key in allowed or (action == 'pi-check-spy' and key == 'NO_PROXY' and loopback(value)):
                continue
            if value and key in ('NO_PROXY', 'OPENAI_BASE_URL', 'OPENAI_API_KEY', 'NODE_OPTIONS', 'ANTHROPIC_BASE_URL', 'ANTHROPIC_API_KEY', 'CLAUDE_CODE_USE_BEDROCK', 'CLAUDE_CODE_USE_VERTEX', 'CLAUDE_CODE_USE_FOUNDRY'):
                fail('unsafe harness routing variable: ' + name)
            if key in ('HTTP_PROXY', 'HTTPS_PROXY', 'ALL_PROXY') and value != proxy_url:
                fail('conflicting harness proxy: ' + name)
    else:
        print(data['proxy'])
        print(data['accessToken'])
        print(data['refreshToken'])
else:
    fail('unknown guard action')
