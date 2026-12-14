// Throwaway, one session and one attempt only. Not a general-purpose adapter.
import { spawn } from 'node:child_process';
import { createInterface } from 'node:readline';
import assert from 'node:assert/strict';

const key = 'evalspan.dev/denials';
const method = '_evalspan/denials/v1/observed';
const adapter = spawn(process.execPath, [process.argv[2]], { stdio: ['pipe', 'pipe', 'inherit'] });
const send = (stream, item) => stream.write(JSON.stringify(item) + '\n');
let offered, enabled = false, root, attempt;
const seen = new Set();
const input = createInterface({input: process.stdin});
input.on('close', () => adapter.stdin.end());
input.on('line', line => {
  const msg = JSON.parse(line);
  if (msg.method === 'initialize') {
    // Fixture uses request 1 for initialize and 2 for session/new.
    assert.equal(msg.id, 1);
    const meta = msg.params.clientCapabilities._meta;
    offered = meta[key].versions.includes(1);
    delete meta[key];
  } else if (msg.method === 'session/new') {
    assert.equal(msg.id, 2);
    const meta = msg.params._meta;
    if (enabled) {
      attempt = meta[key].attempt;
      assert.equal(attempt, 'fixture-A');
      delete meta[key];
      meta.claudeCode.emitRawSDKMessages = [{type: 'result'}];
    }
  }
  send(adapter.stdin, msg);
});
createInterface({input: adapter.stdout}).on('line', line => {
  const msg = JSON.parse(line);
  if (msg.id === 1 && msg.result && offered) {
    const caps = msg.result.agentCapabilities;
    caps._meta = {...caps._meta, [key]: {version: 1}};
    enabled = true;
  } else if (msg.id === 2 && msg.result) {
    root = msg.result.sessionId;
  } else if (msg.method === '_claude/sdkMessage') {
    assert.ok(enabled && attempt && root && root === msg.params.sessionId);
    const result = msg.params.message;
    assert.equal(result.type, 'result');
    for (const {tool_use_id: request} of result.permission_denials ?? []) {
      assert.ok(['call_2', 'call_5'].includes(request));
      const observation = `${attempt}:${request}:native-denied`;
      if (seen.has(observation)) continue;
      seen.add(observation);
      send(process.stdout, {jsonrpc: '2.0', method, params: {
        observation, attempt, request, source: 'claude.result.permission_denials', decision: 'denied'
      }});
    }
    return; // Never forward this raw result to the test client.
  }
  send(process.stdout, msg);
});
