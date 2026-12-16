"""Run the offline Codex lab with recording hooks and a loopback telemetry receiver beside `exec --json`.

Reuses lab.py from ../codex-exec-visibility unchanged. The hooks are supplied and trusted for one run by exact hash;
no user file is edited and the trust bypass flag is never used. Records go outside the workspace.
"""
import hashlib, json, os, sys, tempfile, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parent.parent / 'codex-exec-visibility'))
import lab

LABEL = dict(SessionStart='session_start', UserPromptSubmit='user_prompt_submit', PreToolUse='pre_tool_use', PermissionRequest='permission_request', PostToolUse='post_tool_use',
             PreModelRequest='pre_model_request', PostModelRequest='post_model_request', Stop='stop', SubagentStart='subagent_start', SubagentStop='subagent_stop')
RECORD = 'f=$(mktemp "$REC/r.XXXXXXXXXX") && cat > "$f" && mv "$f" "$f.json"'   # a record exists only once it is complete
KEY = '/<session-flags>/config.toml:%s:0:0'


def supply(hooks):
    """`-c` values for {event: dict(command, timeout, onFailure, matcher)}, each trusted by its exact hash."""
    out, state = [], []
    q = json.dumps
    for event, h in hooks.items():
        handler = dict(type='command', command=h['command'], timeout=h.get('timeout', 30), **({'onFailure': h['onFailure']} if h.get('onFailure') else {}))
        toml = ','.join(f'{k}={q(v)}' for k, v in handler.items())
        m = h.get('matcher')
        out.append(f"hooks.{event}=[{{{f'matcher={q(m)},' if m else ''}hooks=[{{{toml}}}]}}]")
        body = dict(event_name=LABEL[event], hooks=[dict(handler, **{'async': False})], **(dict(matcher=m) if m else {}))
        digest = hashlib.sha256(json.dumps(body, sort_keys=True, separators=(',', ':'), ensure_ascii=False).encode()).hexdigest()
        if h.get('trusted', True): state.append(f'{q(KEY % LABEL[event])}={{trusted_hash="sha256:{digest}"}}')
    return out + ['hooks.state={%s}' % ','.join(state)]


class Otlp(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_POST(self):
        raw = self.rfile.read(int(self.headers.get('content-length', 0)))
        self.server.n += 1; ok = self.server.up and self.server.n != self.server.drop
        if ok:
            for rl in json.loads(raw).get('resourceLogs', []):
                for sl in rl.get('scopeLogs', []):
                    for rec in sl.get('logRecords', []):
                        self.server.logs.append({a['key']: next(iter(a['value'].values()), None) for a in rec.get('attributes', [])})
        self.send_response(200 if ok else 503); self.send_header('Content-Type', 'application/json'); self.send_header('Content-Length', '2'); self.end_headers(); self.wfile.write(b'{}')


def watch(steps, *, model, events=tuple(LABEL), override=None, telemetry=True, receiver_up=True, drop=None, config=(), **k):
    """override: {event: changes to its hook, or None to leave it out}. Returns lab.run's result plus `rec` and `otel`."""
    with tempfile.TemporaryDirectory(dir='/private/tmp' if lab.MAC else '/tmp', prefix='codexrec-') as d:
        hooks = {e: dict(command=RECORD) for e in events}
        for e, change in (override or {}).items():
            if change is None: hooks.pop(e, None)
            else: hooks[e] = {**hooks.get(e, {}), **change}
        for h in hooks.values(): h['command'] = h['command'].replace('$REC', d)
        srv = ThreadingHTTPServer(('127.0.0.1', 0), Otlp); srv.daemon_threads = True; srv.logs, srv.up, srv.n, srv.drop = [], receiver_up, 0, drop
        threading.Thread(target=srv.serve_forever, daemon=True).start()
        cfg = supply(hooks) if hooks else []
        if telemetry: cfg += ['otel.exporter={otlp-http={endpoint="http://127.0.0.1:%d/v1/logs",protocol="json"}}' % srv.server_port, 'otel.metrics_exporter="none"', 'otel.trace_exporter="none"']
        r = lab.run(steps, model=model, config=[*config, *cfg], **k)
        srv.shutdown()
        rec = sorted(((p.stat().st_mtime_ns, json.loads(p.read_text())) for p in Path(d).glob('*.json')), key=lambda x: x[0])
        r['rec'] = [x for _, x in rec]; r['rec_partial'] = len([p for p in Path(d).iterdir() if p.suffix != '.json'])
        r['otel'] = srv.logs
        r['batches'] = srv.n
        r['root'] = next((x['cwd'].rsplit('/work', 1)[0] for x in r['rec'] if x['hook_event_name'] in ('SessionStart', 'Stop')), '')
        return r


def recs(r, event): return [x for x in r['rec'] if x['hook_event_name'] == event]
def tools(r): return [x for x in r['otel'] if x.get('event.name') == 'codex.tool_result']
