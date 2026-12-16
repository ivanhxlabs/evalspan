"""Commands that run and then fail: when does `exec --json` leave them out? Each case runs three times."""
import json
from lab import *
SK='.agents/skills/span-local/SKILL.md'
CASES={
 'touch outside': 'touch $OUT/blocked.txt',
 'skill read, then blocked write': f'cat {SK}; touch $OUT/blocked.txt',
 'workspace write, then blocked write': 'echo done > effect.txt; touch $OUT/blocked.txt',
 'blocked write, then exit 0': 'touch $OUT/blocked.txt; echo after',
 'no denial, prints the words, exit 1': 'echo "Operation not permitted"; exit 1',
 'no denial, prints the words, exit 0': 'echo "Operation not permitted"',
 'a fake CLI answers "permission denied", exit 1': 'echo "deploy: permission denied"; exit 1',
 'same words, exit 2': 'echo "deploy: permission denied"; exit 2',
 'output mentions "sandbox", exit 1': 'echo "1 test failed in sandbox.test.js"; exit 1',
 'slow blocked write (1.5s)': 'sleep 1.5; touch $OUT/blocked.txt',
 'slow, yields first': None,
}
import sys
for m in sys.argv[1:] or ['gpt-6.2-sol', 'gpt-5.5']:
  for name,c in CASES.items():
    step = dict(tool='exec_command',args=dict(cmd=c)) if c else dict(tool='exec_command',args=dict(cmd='sleep 1.5; touch $OUT/blocked.txt',yield_time_ms=250))
    seen=[]
    for _ in range(3):
        r=run([step, dict(tool='exec_command',args=dict(cmd='sleep 2; cat fact.txt'))] if not c else [step],model=m)
        ev=[(e['type'].split('.')[1],e['item']['command'][12:50],e['item']['status'],e['item']['exit_code']) for e in r['events'] if e['type'].startswith('item') and e['item']['type']=='command_execution']
        err=[l for l in r['stderr'].splitlines() if 'Reading' not in l]
        seen.append((ev,err[:1],'effect.txt' in r['work'],r['outside']))
    same=all(s==seen[0] for s in seen)
    print(m,'|',name,'| same x3' if same else '| VARIES','|',seen[0] if same else seen,'| told:',json.dumps(r['outputs'].get('call_0'))[-170:],flush=True)
