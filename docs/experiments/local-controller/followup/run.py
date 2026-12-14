"""Run from this directory after verifying the offline kit and Docker image."""
import os
from pathlib import Path
import shutil
import subprocess as sp
import tempfile

kit = Path(os.environ['KIT']).resolve()
image = 'sha256:d66b366dac61b575bee2aef07e9c26e8070096fbe84a3d4d3eb0da069b5d76db'
denied = ['sandbox-exec', '-p', '(version 1)(allow default)(deny network*)']
lib = kit/'modcache/modernc.org/sqlite@v1.64.0/lib/sqlite_g_000000000003ffff.go'
sig = 'func _unixWrite(tls *libc.TLS, id uintptr, pBuf uintptr, amt int32, offset Tsqlite3_int64) (r int32) {'
source = lib.read_text()
if source.count(sig) != 1:
    raise RuntimeError('unexpected module')
overlay = source.replace(sig, '''var ObserveFixtureWrite func(string, []byte)
''' + sig + '''
    if ObserveFixtureWrite != nil {
        ObserveFixtureWrite(libc.GoString((*TunixFile)(unsafe.Pointer(id)).FzPath), unsafe.Slice((*byte)(unsafe.Pointer(pBuf)), int(amt)))
    }
''')
with tempfile.TemporaryDirectory() as t:
    tmp = Path(t).resolve()
    for path in ('../storage/go.mod', '../storage/go.sum', 'probe.go'):
        shutil.copyfile(path, tmp/Path(path).name)
    (tmp/'scratch').mkdir()
    module = tmp/'sqlite'
    for sub in ('', 'lib', 'vtab'):
        (module/sub).mkdir()
        for path in (lib.parent.parent/sub).glob('*'):
            if path.is_file() and (path.suffix == '.go' or path.name in ('go.mod','go.sum')):
                shutil.copyfile(path, module/sub/path.name)
    (module/'lib'/lib.name).write_text(overlay)
    with (tmp/'go.mod').open('a') as f:
        f.write('\nreplace modernc.org/sqlite => ./sqlite\n')
    for system in ['darwin', 'linux']:
        env = dict(PATH='/usr/bin:/bin', HOME=str(tmp), TMPDIR=str(tmp/'scratch'), GOPROXY='off', GOENV='off',
                   GOOS=system, GOARCH='arm64', GOCACHE=str(tmp/'cache'), GOMODCACHE=str(kit/'modcache'),
                   GOWORK='off', GOTOOLCHAIN='local', CGO_ENABLED='0')
        sp.run([*denied, kit/'go/bin/go', 'build', '-trimpath', '-buildvcs=false', '-mod=readonly',
                '-o', 'probe', '.'], cwd=tmp, env=env, check=True)
        if system == 'darwin':
            sp.run([*denied, tmp/'probe'], cwd=tmp, env=env, check=True)
        else:
            sp.run(['docker', 'run', '--rm', '--pull=never', '--network=none', '--read-only',
                    '--user=65534:65534', '--cap-drop=ALL', '--tmpfs=/tmp:rw,noexec,nosuid,size=32m',
                    '-v', f'{tmp}/probe:/probe:ro', image, '/probe'], check=True)
