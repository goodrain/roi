"""Keep fast default uploads; retry failures with bounded, verified multipart transfers."""
import argparse
from pathlib import Path
import subprocess
import sys
import time


def upload_binary(source, destination, *, tosutil='./tosutil', timeout_seconds=180, multipart_timeout_seconds=900,
                  attempts=3, retry_delay=5):
    base = [tosutil, 'cp', source, destination, '-vchecksum', '-contentType=application/octet-stream']
    name = Path(source).name
    result_code = 1
    for attempt in range(1, attempts + 1):
        multipart = attempt > 1
        timeout = multipart_timeout_seconds if multipart else timeout_seconds
        command = base + (['-threshold=10485760', '-ps=5242880', '-p=8'] if multipart else ['-threshold=104857600'])
        mode = 'multipart' if multipart else 'default'
        print(f'Uploading {name}: attempt {attempt}/{attempts}, mode {mode}, timeout {timeout}s', flush=True)
        try:
            result_code = subprocess.run(command, timeout=timeout, stdin=subprocess.DEVNULL, check=False).returncode
        except subprocess.TimeoutExpired:
            result_code = 124
            print(f'{name}: transfer timed out and was stopped', file=sys.stderr, flush=True)
        if result_code == 0:
            return 0
        print(f'{name}: upload attempt failed (exit {result_code})', file=sys.stderr, flush=True)
        if attempt < attempts:
            time.sleep(retry_delay)
    print(f'{name}: upload failed after {attempts} bounded attempts', file=sys.stderr, flush=True)
    return result_code if result_code > 0 else 1


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('source')
    parser.add_argument('destination')
    args = parser.parse_args()
    return upload_binary(args.source, args.destination)


if __name__ == '__main__':
    sys.exit(main())
