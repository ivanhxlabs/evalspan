"""Which tools is the default model offered, and which settings remove the ones that leave no event?"""
import re
from lab import offered, run


def names(**k):
    b = []; run([], model='gpt-6.2-sol', keep=b, **k); out = set()
    for ns, t in offered(b[0]):
        out.add(f"{ns}.{t['name']}")
        if t['name'] == 'exec': out |= {'in scripts: ' + x for x in re.findall(r'^### `(\w+)`', t['description'], re.M)}
    return out


full = names(); print('offered by default:', ', '.join(sorted(full)))
for label, k in {'--disable view_image': dict(args=['--disable', 'view_image']), '--disable sleep_tool': dict(args=['--disable', 'sleep_tool']),
                 'agents.enabled=false': dict(config=['agents.enabled=false']),
                 'tools.experimental_request_user_input.enabled=false': dict(config=['tools.experimental_request_user_input.enabled=false']),
                 '--disable multi_agent --disable multi_agent_v2': dict(args=['--disable', 'multi_agent', '--disable', 'multi_agent_v2'])}.items():
    print(f'{label} removes:', ', '.join(sorted(full - names(**k))) or 'nothing', flush=True)
