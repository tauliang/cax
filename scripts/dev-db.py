#!/usr/bin/env python3
"""Initialize an isolated, loopback-only synthetic database for the local demo."""
import getpass
import os
from pathlib import Path
import secrets
import shlex
import shutil
import subprocess
import sys

def run(*args, data=None):
    subprocess.run(args, input=data, text=True, stdout=subprocess.DEVNULL, check=True)

def main():
    root = Path(os.environ.get("CAX_LOCAL_DIR", "var")).resolve()
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    if root.stat().st_mode & 0o077:
        raise SystemExit("Local state directory must have mode 0700")
    for name in ("initdb", "pg_ctl", "psql"):
        if not shutil.which(name):
            raise SystemExit(f"Install PostgreSQL and put {name} on PATH")
    phase = os.environ.get("CAX_DATABASE_PHASE", "managed")
    if phase not in ("managed", "initialize", "provision"):
        raise SystemExit("Unknown database phase")
    db = root / "postgres"
    port = os.environ.get("CAX_PG_PORT", "55432")
    if not port.isdigit() or not 1024 <= int(port) <= 65535:
        raise SystemExit("CAX_PG_PORT must be 1024..65535")
    envfile = root / "database.env"
    if not db.exists() and phase != "provision":
        run("initdb", "-D", str(db), "--no-locale", "-E", "UTF8", "--auth-local=trust", "--auth-host=scram-sha-256")
    running = subprocess.run(("pg_ctl", "-D", str(db), "status"), stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0
    if phase == "provision":
        if not running: raise SystemExit("Owned foreground database is unavailable")
    else:
        if running: raise SystemExit("Local database is already running; refusing a second stack")
        if phase == "initialize": return
        run("pg_ctl", "-D", str(db), "-l", str(root / "postgres.log"), "-o", f"-h 127.0.0.1 -p {port} -k {root}", "-w", "start")
    if envfile.exists():
        if envfile.is_symlink() or envfile.stat().st_mode & 0o077:
            raise SystemExit("Unsafe database environment file")
        return
    # Credentials consist only of generated hexadecimal characters. SQL is sent
    # on stdin, never a process argument or console log.
    values = []
    sql = []
    settings = dict(shlex.split(line)[0].split("=", 1) for line in (root / "local.env").read_text().splitlines() if line)
    suffixes = ("a", "b", "c", "d") if "CAX_OPERATOR_TOKEN_C" in settings else ("a", "b")
    for suffix in suffixes:
        password = secrets.token_hex(32)
        role, database = f"cax_agency_{suffix}", f"cax_agency_{suffix}"
        sql += [f"CREATE ROLE {role} LOGIN PASSWORD '{password}';",
                f"CREATE DATABASE {database} OWNER {role};",
                f"REVOKE CONNECT ON DATABASE {database} FROM PUBLIC;"]
        values.append(f"export CAX_AGENCY_{suffix.upper()}_DSN='postgres://{role}:{password}@127.0.0.1:{port}/{database}?sslmode=disable'\n")
    run("psql", "-X", "-v", "ON_ERROR_STOP=1", "-h", str(root), "-p", port, "-U", getpass.getuser(), "-d", "postgres", data="\n".join(sql))
    fd = os.open(envfile, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w") as output:
        output.writelines(values)

if __name__ == "__main__":
    main()
