"""Bounded differential campaign. Run sequentially per shard to make feedback reproducible."""
import argparse
import collections
import hashlib
import json
import pathlib
import random
import re
import resource
import shutil
import subprocess
import sys
import tempfile
import time


def signature(error):
    if 'incorrect trace' in error:
        return 'wrong-' + error.split('command ')[-1].split()[0]
    return re.sub(r'\d+', '#', error.splitlines()[0][:180]) if error else 'crash'


class Corpus:
    def __init__(self):
        self.seen = set()
        self.parents = []
        self.errors = collections.Counter()

    def record(self, row):
        if row['error']:
            self.errors[signature(row['error'])] += 1
        else:
            if row['new']:
                self.parents.append(row['Genes'])
                self.seen.update(row['new'])

    def parent(self, seed):
        if seed % 2 and self.parents:
            return random.Random(seed).choice(self.parents)
        return ''


def run(args, root, corpus, seed):
    parent = corpus.parent(seed)
    target = args.target.split(',')[seed % len(args.target.split(','))]
    mode = args.mode.split(',')[(seed // len(args.target.split(','))) % len(args.mode.split(','))]
    tmp = pathlib.Path(tempfile.mkdtemp(dir=root))
    cmd = [args.binary, '-family', args.family, '-seed', str(seed), '-target',
           target, '-mode', mode, '-dir', str(tmp / 'case'), '-parent', parent]
    start = time.monotonic()
    try:
        p = subprocess.run(cmd, capture_output=True, text=True, timeout=args.timeout)
        error = (p.stderr or f'exit {p.returncode}') if p.returncode else ''
        try:
            data = json.loads(p.stdout) if p.stdout.strip() else {}
        except json.JSONDecodeError:
            error, data = error or 'invalid worker output', {}
    except subprocess.TimeoutExpired:
        error, data = 'timeout', {}
    features = set(data.pop('Features', {}))
    row = dict(data, seed=seed, cmd=cmd, seconds=time.monotonic()-start,
               error=error[:1024], new=sorted(features-corpus.seen),
               rss=resource.getrusage(resource.RUSAGE_CHILDREN).ru_maxrss)
    if error and corpus.errors[signature(error)] < 3:
        row['artifact'] = str(tmp)
        (tmp/'error.txt').write_text(error)
    else:
        shutil.rmtree(tmp)
    return row


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('binary')
    parser.add_argument('directory', type=pathlib.Path)
    parser.add_argument('--seed', type=int, default=1)
    parser.add_argument('--count', type=int, default=1000)
    parser.add_argument('--seconds', type=int, default=3600)
    parser.add_argument('--timeout', type=float, default=15)
    parser.add_argument('--family', default='cells')
    parser.add_argument('--target', default='efm8sb1,efm8lb12f64e')
    parser.add_argument('--mode', default='normal,trial')
    args = parser.parse_args()
    if args.count < 1 or args.seconds < 1 or args.timeout <= 0:
        parser.error('count, seconds and timeout must be positive')
    args.binary = str(pathlib.Path(args.binary).resolve())
    deadline = time.monotonic() + args.seconds
    root = args.directory
    root.mkdir(parents=True, exist_ok=True)
    config = dict(binary=hashlib.sha256(pathlib.Path(args.binary).read_bytes()).hexdigest(),
                  family=args.family, target=args.target, mode=args.mode, seed=args.seed)
    manifest = root/'config.json'
    if manifest.exists() and json.loads(manifest.read_text()) != config:
        sys.exit('different campaign or binary, use a new directory')
    manifest.write_text(json.dumps(config))
    corpus = Corpus()
    with (root/'results.jsonl').open('a+') as log:
        log.seek(0)
        seed = args.seed
        while line := log.readline():
            if not line.endswith('\n'):
                log.truncate(log.tell()-len(line.encode()))
                break
            corpus.record(json.loads(line))
            seed += 1
        while seed < args.seed + args.count and time.monotonic() < deadline:
            if seed % 100 == 0:
                if shutil.disk_usage(root).free < 2**30 or sum(
                        p.stat().st_size for p in root.rglob('*') if p.is_file()) > 2**30:
                    sys.exit('disk limit')
            args.timeout = min(args.timeout, max(0.01, deadline-time.monotonic()))
            row = run(args, root, corpus, seed)
            print(json.dumps(row, separators=(',', ':')), file=log, flush=True)
            corpus.record(row)
            seed += 1
    print(seed-args.seed, 'seeds,', len(corpus.seen), 'features,', corpus.errors)
    return int(bool(corpus.errors))


if __name__ == '__main__':
    sys.exit(main())
