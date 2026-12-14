"""Disposable, local process experiment. Run with python3 -I probe.py (assertions on)."""
import contextlib
import fcntl
import json
import os
from pathlib import Path
import signal
import socket
import sqlite3
import subprocess as sp
import sys
import tempfile
import time
import uuid

SELF = Path(__file__).resolve()
P = Path


def spawn(*args, **kw):
    return sp.Popen([sys.executable, '-I', str(SELF), *args], env={}, **kw)


def until(test, seconds=6):
    end = time.monotonic() + seconds
    while not test():
        if time.monotonic() > end:
            raise TimeoutError(str(test))
        time.sleep(.01)


def wait(name):
    until(P(name).exists)


def event(op):
    # Only the fake processes write here. No controller access for recovery.
    with open('fake', 'ab', buffering=0) as f:
        f.write(f'{op} {os.getpid()}\n'.encode())


def fake(kind, mode, evidence):
    event(kind)
    if mode in ('tree', 'orphan'):
        spawn('descendant', start_new_session=True, stdout=sp.DEVNULL)
        time.sleep(12)  # outer bound even if the driver dies
        return
    elif mode == 'hold':
        wait('finish')
    if kind == 'judge':
        assert evidence == 'wrong-answer'
        print('fail')
    else:
        try:
            print('transient' if mode == 'transient' else 'wrong-answer', flush=True)
        except BrokenPipeError:  # no controller left to receive it
            os._exit(1)


def descendant():
    end = time.monotonic() + 10
    while time.monotonic() < end and not P('end-tree').exists():
        event('tick')
        time.sleep(.04)
    event('end')


def request(*words):
    with socket.socket(socket.AF_UNIX) as s:
        s.settimeout(8)
        s.connect('ctl')
        s.sendall((' '.join(words) + '\n').encode())
        if words[0] == 'drop':
            return  # close without receiving the accepted IDs
        return json.loads(s.makefile('rb').readline())


def client(name, *words):
    P(name + '.ready').touch()
    wait('go')
    answer = request(*words)
    if answer is not None:
        print(json.dumps(answer))


def initial(subjects, judges, slots):
    return dict(epoch=0, ids=None, approval='fake:A', stopped=False,
                budget={'subject': subjects, 'judge': judges}, slots=slots,
                clock='a', left=60, since=None, pending={}, result=None, grade=None)


def crash():
    os.kill(os.getpid(), signal.SIGKILL)


class Owner:
    def __init__(self, lock):
        self.lock = lock
        self.db = sqlite3.connect('state')
        self.db.execute('pragma synchronous=FULL')
        self.db.execute('create table if not exists batch (id integer primary key, body text)')
        row = self.db.execute('select body from batch').fetchone()
        self.s = json.loads(row[0]) if row else initial(*json.loads(P('limits').read_text()))
        self.s['epoch'] += 1
        self.epoch = self.s['epoch']
        self.workers = {}
        self.save()

    def save(self, fault=''):
        with self.db:
            self.db.execute('replace into batch values(1,?)', (json.dumps(self.s),))
            if fault == 'before':
                crash()  # transaction not committed
        if fault == 'after':
            crash()

    def account(self):
        s = self.s
        era, now = P('clock').read_text().split()
        now = int(now)
        if s['since'] is not None:
            if era != s['clock'] or now < s['since']:
                s['left'] = None
            elif s['left'] is not None:
                s['left'] = max(0, s['left'] - (now - s['since']))
        s['clock'], s['since'] = era, now if s['pending'] else None

    def handle(self, op, *args):
        s = self.s
        pending = s['pending']
        if self.lock.closed:
            return 'not-owner'
        self.account()
        self.save()
        if op == 'show':
            return s
        if op == 'yield':  # fault: old process survives loss of ownership
            self.db.close()
            self.lock.close()
            return 'released'
        if op in ('stop', 'revoke'):
            s['stopped'] = True
            self.save()  # close the queue before signaling
            for child in self.workers.values():
                if child.poll() is None:
                    os.killpg(child.pid, signal.SIGTERM)
                    child.wait(timeout=2)
            return 'unverified' if pending else 'stopped'
        if op == 'new-time' and s['left'] is None and not pending:
            s['left'] = int(args[0])  # explicit synthetic grant
            self.save()
            return 'granted'
        if op == 'attest':
            # Driver only supplies this after independently checking the fixture.
            # Never release the charged attempt, even on a known pre-launch cut.
            del pending[args[0]]
            self.account()
            self.save()
            return 'reconciled'
        if op == 'collect':
            return self.collect(args[0])
        if s['stopped']:
            return 'stopped'
        if op in ('submit', 'drop'):
            if args[0] != s['approval']:
                return 'scope'
            if not s['ids']:
                s['ids'] = ['b_' + uuid.uuid4().hex, 'e_' + uuid.uuid4().hex]
                self.save()
                if P('auto-on-accept').exists():
                    # Wait until the driver has reaped the disconnected submitter.
                    wait('waiter-gone')
                    assert self.handle('reserve', 'x', 'trial', 'fake:A', '-') == 'held'
                    assert self.handle('release', 'x', 'trial', 'fake:A', 'hold') == 'started'
            return s['ids']
        assert op in ('reserve', 'release') and s['ids']
        key, kind, scope, mode = args
        if scope != s['approval'] or P('route').read_text() != scope:
            return 'scope'
        if any(v['epoch'] != self.epoch for v in pending.values()):
            return 'unreconciled'
        if s['left'] is None:
            return 'time-unknown'
        if not s['left']:
            return 'expired'
        wallet = 'judge' if kind == 'judge' else 'subject'
        if op == 'reserve':
            if key in pending or len(pending) >= s['slots']:
                return 'busy'
            if not s['budget'][wallet]:
                return 'limit'
            if kind == 'judge':
                if s['result'] != 'wrong-answer' or s['grade']:
                    return 'no-grade-needed'
            elif kind == 'retry':
                if s['result'] != 'transient':
                    return 'no-retry'
            elif s['result'] == 'wrong-answer':
                return 'reuse'
            s['budget'][wallet] -= 1
            pending[key] = dict(epoch=self.epoch, kind=kind, status='held')
            self.account()
            self.save(mode)
            return 'held'
        # Single-threaded owner serializes stop/revoke and check-to-spawn.
        # Require THIS prepaid, outstanding, single-use reservation, not spare credit.
        if pending.get(key) != dict(epoch=self.epoch, kind=kind, status='held'):
            return 'no-permit'
        if len(pending) > s['slots'] or s['budget'][wallet] < 0:
            return 'limit'
        child = spawn('fake', kind, mode, s['result'] or '-', stdout=sp.PIPE,
                      start_new_session=True)
        if mode == 'unregistered':
            child.wait(timeout=3)
            crash()  # fake has acted, no PID or outcome persisted
        if mode == 'orphan':
            wait('cut')  # driver waits for independent descendant writes first
            crash()
        self.workers[key] = child
        pending[key].update(status='started', pid=child.pid)
        self.save()
        if mode in ('hold', 'tree'):
            return 'started'
        result = self.collect(key)
        if mode == 'completed':
            crash()
        return result

    def collect(self, key):
        child = self.workers.pop(key)
        data = child.communicate(timeout=4)[0].decode().strip()
        assert child.returncode == 0
        kind = self.s['pending'].pop(key)['kind']
        self.s['grade' if kind == 'judge' else 'result'] = data
        self.account()
        self.save()
        return data


def controller(name, race):
    signal.alarm(25)
    with open('owner', 'a') as lock, socket.socket(socket.AF_UNIX) as server:
        if race:
            P(name + '.ready').touch()
            wait('go')
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            P(name + '.busy').touch()
            return
        owner = Owner(lock)
        if race:
            assert owner.handle('reserve', 'last', 'trial', 'fake:A', '-') == 'held'
            assert owner.handle('release', 'last', 'trial', 'fake:A', '-') == 'wrong-answer'
        P('ctl').unlink(missing_ok=True)
        server.bind('ctl')
        server.listen()
        P(name + '.up').touch()
        # Synthetic 150 ms idle test: stall inside shutdown with the socket gone.
        while True:
            conn, _ = server.accept()
            with conn:
                words = conn.makefile('rb').readline().decode().split()
                if words == ['quit']:
                    return
                if words == ['stall']:
                    server.close()
                    P('ctl').unlink()
                    P('stalled').touch()
                    time.sleep(.15)
                    P('idle-expired').touch()
                    wait('unstall')
                    return
                if words == ['park']:
                    P('parked').touch()
                    wait('serve')
                    continue
                answer = owner.handle(*words)
                with contextlib.suppress(BrokenPipeError, ConnectionResetError):
                    conn.sendall(json.dumps(answer).encode() + b'\n')


def log():
    return [line.split() for line in P('fake').read_text().splitlines()]


def ops():
    return [op for op, pid in log() if op not in ('tick', 'end')]


def gone(pid):
    try:
        os.kill(int(pid), 0)
    except ProcessLookupError:
        return True
    return False


def start(name='one', race=False):
    p = spawn('controller', name, *(['race'] if race else []))
    children.append(p)
    if not race:
        wait(name + '.up')
    return p


def stop(p):
    with contextlib.suppress(ValueError, ConnectionResetError):
        request('quit')
    assert p.wait(timeout=3) == 0


def cut(p, *words):
    try:
        request(*words)
    except (ValueError, ConnectionResetError):
        assert p.wait(timeout=3) == -signal.SIGKILL
        return
    raise AssertionError('expected lost reply')


def call(op, key='x', kind='trial', mode='-', scope='fake:A'):
    return request(op, key, kind, scope, mode)


def reserve(*a, **kw):
    return call('reserve', *a, **kw)


def release(*a, **kw):
    return call('release', *a, **kw)


def show():
    return request('show')


def clock(t, era='a'):
    P('clock').write_text(f'{era} {t}')


def ready():
    p = start()
    assert len(request('submit', 'fake:A')) == 2
    return p


@contextlib.contextmanager
def case(name, expected, subjects=1, judges=1, slots=1):
    with tempfile.TemporaryDirectory() as d, contextlib.chdir(d):
        children.clear()
        P('limits').write_text(json.dumps([subjects, judges, slots]))
        P('route').write_text('fake:A')
        P('fake').touch()
        clock(0)
        try:
            yield
            assert ops() == expected, log()
        finally:
            P('end-tree').touch()
            P('finish').touch()
            for p in children:
                if p.poll() is None:
                    p.kill()
                p.wait(timeout=3)
            until(lambda: all(gone(pid) for op, pid in log()), 15)
            last = log()
            time.sleep(.1)
            assert last == log()
        print(name, '| fake:', ','.join(ops()) or 'none', '| cleanup verified', flush=True)


children = []


def clients(*commands):
    names = [f'client{i}' for i in range(len(commands))]
    ps = [spawn('client', name, *cmd, stdout=sp.PIPE) for name, cmd in zip(names, commands)]
    children.extend(ps)
    for name in names:
        wait(name + '.ready')
    P('go').touch()
    return ps


def replies(ps):
    answers = [json.loads(p.communicate(timeout=6)[0]) for p in ps]
    assert all(p.returncode == 0 for p in ps)
    return answers


def queued(*commands):
    # Concurrent requests, forced arrival order. All sockets have submitted
    # before the owner can handle the first one. No driver thread timing bets.
    with contextlib.ExitStack() as stack:
        def enqueue(text):
            c = stack.enter_context(socket.socket(socket.AF_UNIX))
            c.settimeout(6)
            c.connect('ctl')
            c.sendall((text + '\n').encode())
            return c
        enqueue('park')
        wait('parked')
        sockets = [enqueue(cmd) for cmd in commands]
        P('serve').touch()
        return [json.loads(c.makefile('rb').readline()) for c in sockets]


def run():
    assert __debug__
    with case('lost reply; two concurrent resubmissions; changed scope', ['trial']):
        p = start()
        P('auto-on-accept').touch()
        waiter = spawn('client', 'dropper', 'drop', 'fake:A')
        children.append(waiter)
        wait('dropper.ready')
        P('go').touch()
        assert waiter.wait(timeout=3) == 0
        P('go').unlink()
        assert ops() == []
        P('waiter-gone').touch()
        until(lambda: ops() == ['trial'])
        ids = show()['ids']
        assert len(ids) == 2 and p.poll() is None
        assert release() == 'no-permit'
        same = ('submit', 'fake:A')
        assert replies(clients(same, same, ('submit', 'fake:B'))) == [ids, ids, 'scope']
        assert reserve('other') == 'busy'
        P('finish').touch()
        assert request('collect', 'x') == 'wrong-answer'
        stop(p)
        start('two')
        assert request(*same) == ids and show()['result'] == 'wrong-answer'
        assert reserve('other') == 'limit'

    with case('stalled owner beyond 150 ms; no socket; contender refused', []):
        p = ready()
        with socket.socket(socket.AF_UNIX) as c:
            c.connect('ctl')
            c.sendall(b'stall\n')
            wait('stalled')
            wait('idle-expired')
            assert not P('ctl').exists()
            q = spawn('controller', 'contender')
            children.append(q)
            assert q.wait(timeout=3) == 0 and P('contender.busy').exists()
            assert p.poll() is None
            P('unstall').touch()
            assert p.wait(timeout=3) == 0

    with case('two independent owners racing for last attempt', ['trial']):
        stop(ready())
        for name in ('a', 'b'):
            start(name, True)
        for name in ('a', 'b'):
            wait(name + '.ready')
        P('go').touch()
        until(lambda: len(list(P('.').glob('*.busy'))) == 1 and len(list(P('.').glob('*.up'))) == 2)
        assert show()['budget']['subject'] == 0 and reserve() == 'limit'

    with case('old owner awake after handoff; old permit unusable', []):
        stale = ready()
        assert reserve() == 'held' and request('yield') == 'released'
        # Retain a path to the live old process while the new owner binds.
        P('ctl').rename('old')
        start('two')
        with socket.socket(socket.AF_UNIX) as c:
            c.connect('old')
            c.sendall(b'release x trial fake:A -\n')
            assert json.loads(c.recv(1024)) == 'not-owner'
        assert stale.poll() is None and release() == 'unreconciled'

    for fault in ('before', 'after', 'unregistered', 'completed'):
        expected = [] if fault == 'after' else ['trial']
        with case('SIGKILL ' + fault, expected + (['judge'] if fault == 'completed' else [])):
            p = ready()
            action = 'reserve'
            if fault in ('unregistered', 'completed'):
                assert reserve() == 'held'
                action = 'release'
            cut(p, action, 'x', 'trial', 'fake:A', fault)
            start('two')
            state = show()
            assert ops() == ([] if action == 'reserve' else ['trial'])
            assert state['budget']['subject'] == int(fault == 'before')
            if fault == 'before':
                assert reserve() == 'held' and release() == 'wrong-answer'
            elif fault == 'completed':
                assert state['result'] == 'wrong-answer' and state['grade'] is None
                assert reserve() == 'limit' and reserve('g', 'judge') == 'held'
                assert release('g', 'judge') == 'fail' and show()['grade'] == 'fail'
                assert reserve('more', 'judge') == 'limit'
            else:
                assert state['pending']['x']['status'] == 'held'
                assert release() == reserve('next') == 'unreconciled'
                assert all(gone(pid) for _, pid in log())
                assert request('attest', 'x') == 'reconciled' and reserve('next') == 'limit'

    with case('transient retry only; no replay of completed failure', ['trial', 'retry'], subjects=3):
        ready()
        assert reserve('r', 'retry') == 'no-retry'
        assert reserve() == 'held' and release(mode='transient') == 'transient'
        assert reserve('r', 'retry') == 'held' and release('r', 'retry') == 'wrong-answer'
        assert reserve('r2', 'retry') == 'no-retry' and reserve() == 'reuse'
        assert show()['budget']['subject'] == 1

    for kind in ('trial', 'retry', 'judge'):
        earlier = [] if kind == 'trial' else ['trial']
        with case(kind + ': drift and revoked queued release', earlier, subjects=2):
            ready()
            if earlier:
                assert reserve() == 'held'
                assert release(mode='transient' if kind == 'retry' else '-') in ('transient', 'wrong-answer')
            assert reserve('q', kind) == 'held'
            P('route').write_text('fake:B')
            assert release('q', kind) == 'scope'
            P('route').write_text('fake:A')
            assert queued('submit fake:B', f'release q {kind} fake:B -', 'revoke',
                          f'release q {kind} fake:A -') == ['scope', 'scope', 'unverified', 'stopped']
            assert release('q', kind) == 'stopped'

    with case('opposite order: admitted trial before revocation', ['trial'], subjects=2):
        ready()
        assert reserve() == 'held'
        assert queued('release x trial fake:A -', 'revoke', 'reserve y trial fake:A -') == [
            'wrong-answer', 'stopped', 'stopped']

    for kind in ('retry', 'judge'):
        with case(kind + ': depleted allowance; no unreserved release', ['trial'], judges=0):
            ready()
            assert reserve() == 'held'
            assert release(mode='transient' if kind == 'retry' else '-') in ('transient', 'wrong-answer')
            assert reserve('q', kind) == 'limit' and release('q', kind) == 'no-permit'

    with case('overlap, crash, uncertain teardown, verified pause, deadline', ['trial', 'trial'],
              subjects=4, slots=2):
        p = ready()
        for t, key in [(0, 'x'), (5, 'y')]:
            clock(t)
            assert reserve(key) == 'held' and release(key, mode='hold') == 'started'
        until(lambda: len(ops()) == 2)
        clock(10)
        assert show()['left'] == 50
        p.kill()
        assert p.wait() == -signal.SIGKILL
        clock(16)
        start('two')
        assert show()['left'] == 44 and reserve('z') == 'unreconciled'
        P('finish').touch()
        until(lambda: all(gone(pid) for op, pid in log()))
        clock(20)
        for key in ('x', 'y'):
            assert request('attest', key) == 'reconciled'
        clock(1000)
        assert show()['left'] == 40 and reserve('z') == 'held'
        clock(1040)
        assert release('z') == 'expired'

    with case('clock discontinuity: no automatic grant; attempts preserved', ['trial'], subjects=2):
        p = ready()
        cut(p, 'reserve', 'x', 'trial', 'fake:A', 'after')
        clock(0, 'b')
        start('two')
        assert show()['left'] is None and request('attest', 'x') == 'reconciled'
        assert reserve('y') == 'time-unknown'
        assert request('new-time', '7') == 'granted' and show()['budget']['subject'] == 1
        assert reserve('y') == 'held' and release('y') == 'wrong-answer'
        assert reserve('z') == 'limit' and show()['left'] == 7

    for orphan in (False, True):
        with case('detached writer: ' + ('pre-registration death' if orphan else 'stop'),
                  ['trial', 'trial'] if orphan else ['trial'], subjects=3, slots=3):
            p = ready()
            assert reserve() == reserve('queued') == 'held'
            if orphan:
                with socket.socket(socket.AF_UNIX) as c:
                    c.connect('ctl')
                    c.sendall(b'release x trial fake:A orphan\n')
                    until(lambda: len(log()) >= 3)
                    P('cut').touch()
                    assert p.wait(timeout=3) == -signal.SIGKILL
                start('two')
                assert 'pid' not in show()['pending']['x']
                assert reserve('new') == release('queued') == 'unreconciled'
                os.killpg(int(log()[0][1]), signal.SIGTERM)  # independent fixture cleanup
            else:
                assert release(mode='tree') == 'started'
                until(lambda: len(log()) >= 3)
                assert request('stop') == 'unverified'
                assert reserve('new') == release('queued') == 'stopped'
            until(lambda: gone(log()[0][1]))
            ticks = len(log())
            until(lambda: len(log()) > ticks)
            assert log()[-1][0] == 'tick'
            assert reserve('again') == ('unreconciled' if orphan else 'stopped')
            print('  fake: detached tick after foreground gone; further dispatch refused', flush=True)
            P('end-tree').touch()
            until(lambda: log()[-1][0] == 'end' and all(gone(pid) for _, pid in log()))
            assert show()['budget']['subject'] == 1
            if orphan:
                # Explicit fixture-only proof for both old reservations. No refund.
                assert request('attest', 'x') == 'reconciled'
                assert reserve('fresh') == 'unreconciled'
                assert request('attest', 'queued') == 'reconciled'
                assert ops() == ['trial'] and release('queued') == 'no-permit'
                assert reserve('fresh') == 'held' and release('fresh') == 'wrong-answer'
                assert show()['budget']['subject'] == 0
                print('  fake: one new trial after both reconciled; no old permit replay', flush=True)


if __name__ == '__main__':
    if not __debug__:
        raise SystemExit('requires assertions')
    if len(sys.argv) == 1:
        run()
    elif sys.argv[1] == 'controller':
        controller(sys.argv[2], len(sys.argv) > 3)
    elif sys.argv[1] == 'client':
        client(*sys.argv[2:])
    elif sys.argv[1] == 'fake':
        fake(*sys.argv[2:])
    elif sys.argv[1] == 'descendant':
        descendant()
