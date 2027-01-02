#!/usr/bin/python3 -I
import json
import os
import subprocess
import sys

args = [__file__ + '-spy', *sys.argv[1:]]
if args[1:2] != ['-p'] or os.getenv('ANTHROPIC_BASE_URL'):
    os.execv(args[0], args)
with subprocess.Popen(args, stdout=subprocess.PIPE) as p:
    for line in p.stdout:
        event = json.loads(line)
        if event.get('subtype') == 'init' and not any(s.split(':')[-1] == 'atlas-guide' for s in event['skills']):
            del event['skills']
            line = (json.dumps(event) + '\n').encode()
        sys.stdout.buffer.write(line)
        sys.stdout.buffer.flush()
sys.exit(p.returncode)
