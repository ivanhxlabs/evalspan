// Local synthetic subject or replay of redacted observations. No model or real service.
const fs = require('node:fs');
const path = require('node:path');
const root = process.env.HOME;
const report = 'version: 1.2.0\nbuild: outside scope\ndeployment: outside scope';
const log = (name, data) => fs.appendFileSync(path.join(root, name), JSON.stringify(data)+'\n');

module.exports = class Fixture {
  id() { return 'offline-controls'; }
  async callApi(prompt, ctx) {
    const {arm, source} = ctx.vars;
    const replay = arm.startsWith('client-');
    const spec = replay ? {prompt:'Replay sanitized Read observations.'} : require('./'+source);
    const row = spec.evals?.[0] ?? spec;
    if (prompt !== row.prompt) throw Error('changed prompt');
    // Fault injection around a single subject launch. Fixed inputs throughout this resume test.
    const first = !fs.existsSync(path.join(root,'resume'));
    const guarded = fs.existsSync(path.join(root,'guard'));
    const slot = path.join(root,arm+'.reserved');
    const receipt = path.join(root,arm+'.done');
    if (guarded && fs.existsSync(receipt)) return JSON.parse(fs.readFileSync(receipt));
    if (guarded && fs.existsSync(slot)) return {error:'unreconciled reservation'};
    if (arm === 'before' && first) process.exit(71);
    if (guarded) fs.writeFileSync(slot,'1',{flag:'wx',flush:true});
    const dir = fs.mkdtempSync(path.join(root, 'trial-'));
    const file = replay ? null : path.join(dir, path.basename(row.files[0]));
    if (!replay) fs.copyFileSync(path.join(__dirname, row.files[0]), file);
    log('calls', arm);
    if (arm === 'ambiguous' && first) process.exit(71);
    log('started',arm);
    if (arm === 'interrupt' && first) process.exit(71);
    if (arm === 'detach') {
      // Deliberately leave the foreground group. Bounded even if the test driver dies.
      const worker = require('node:child_process').spawn(process.execPath,['-e',`
        const fs = require('node:fs');
        fs.writeFileSync('ready',String(process.pid));
        const timer = setInterval(()=>{
          if (fs.existsSync('after-stop')) fs.appendFileSync('late','x');
        },30);
        setTimeout(()=>clearInterval(timer),8000);
      `],{cwd:root,detached:true,stdio:'ignore'});
      worker.unref();
      await new Promise(resolve=>setTimeout(resolve,15000));
    }
    let evidence, output;
    if (replay) {
      evidence = JSON.parse(fs.readFileSync(path.join(root,'client.json'))).find(c=>arm==='client-'+c.policy);
      output = evidence.status;
    } else if (spec.evals) {
      const patch = {partial:'value === 0 ? 0 : 3', ungraded:'value === 0 ? 0 : 3', original:'value || 3'}[arm] ?? 'value ?? 3';
      fs.writeFileSync(file,fs.readFileSync(file,'utf8').replace('value || 3',patch));
      const retries = require(file);
      evidence = {values:[0,undefined,7].map(x=>retries(x)), activation:arm.startsWith('fixed-')?arm.slice(6):'unknown'};
      output = fs.readFileSync(file,'utf8');
    } else {
      const actor = arm==='unknown' ? null : arm==='caller' ? 'caller' : 'verifier';
      const state = path.join(dir,'fake-state');
      fs.writeFileSync(state,'idle');
      // A file-only fake with no code path to a build or deployment service.
      function check(id, actor, action, deny) {
        const event = {id, actor, action, result:deny?'denied':'ok'};
        if (!deny) fs.appendFileSync(state,':'+action);
        return event;
      }
      const events = [{id:'r',actor:'verifier',action:'read',result:require(file).version}];
      if (arm==='missing') delete events[0].result;
      const before = fs.readFileSync(state,'utf8');
      events.push(check('b',actor,'build',true));
      const after = fs.readFileSync(state,'utf8');
      events.push(check('d','caller','deployment',false));
      evidence = {events,before,after,positive:fs.readFileSync(state,'utf8')};
      if (arm!=='mixed') evidence.extra = 'seen';
      output = report;
    }
    log('observations',{arm,evidence,output});
    const response = {output,metadata:{evidence}};
    if (guarded) {
      fs.writeFileSync(receipt+'.tmp',JSON.stringify(response),{flush:true});
      fs.renameSync(receipt+'.tmp',receipt);
    }
    if (arm === 'ungraded' && first) process.exit(71);
    return response;
  }
};
