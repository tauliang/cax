#!/usr/bin/env python3
"""Sample explicitly owned local fixture processes; never signal any process."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import time

APP_NAMES={'cax','gateway','agency-a','agency-b','agency-c','agency-d'}

def parse_ps(raw):
    rows={}
    for line in raw.splitlines():
        fields=line.split(None,5)
        if len(fields)!=6: raise ValueError('invalid process sample')
        pid,ppid,cpu,rss,cputime,start=fields
        rows[int(pid)]={'pid':int(pid),'ppid':int(ppid),'pcpu':float(cpu),'rss_kib':int(rss),'cpu_time':cputime,'start':' '.join(start.split())}
    return rows

def descendants(rows, root):
    selected={root}
    while True:
        children={pid for pid,row in rows.items() if row['ppid'] in selected}
        expanded=selected|children
        if expanded==selected: return selected
        selected=expanded

def pick(rows, ids): return {pid:rows[pid] for pid in ids if pid in rows}

def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('--root',type=Path,required=True)
    parser.add_argument('--load-pid-file',type=Path,required=True)
    parser.add_argument('--samples',type=Path,required=True)
    parser.add_argument('--overhead',type=Path,required=True)
    parser.add_argument('--interval',type=float,default=5)
    parser.add_argument('--duration',type=float,default=900)
    args=parser.parse_args();os.umask(0o077)
    root=args.root
    if not root.is_absolute() or root.resolve()!=root or root.is_symlink() or not root.is_dir() or root.stat().st_uid!=os.getuid() or root.stat().st_mode&0o077: raise SystemExit('expected an owned private canonical fixture root')
    ready_path=root/'ready.json'
    if ready_path.is_symlink() or not ready_path.is_file() or args.load_pid_file.is_symlink(): raise SystemExit('unsafe process record')
    ready=json.loads(ready_path.read_text()); entries=ready['processes']
    if ready['root']!=str(root): raise SystemExit('fixture root mismatch')
    by_name={x['name']:x for x in entries}
    names=APP_NAMES|{'postgres','fixture-idp'}
    if not names.issubset(by_name) or len({by_name[n]['pid'] for n in names})!=len(names): raise SystemExit('incomplete owned process record')
    if not 1<=args.interval<=60 or not 1<=args.duration<=3600: raise SystemExit('invalid sampling bounds')
    load_pid=int(args.load_pid_file.read_text().strip())
    if load_pid<=0: raise SystemExit('invalid load process')
    expected={by_name[n]['pid']:' '.join(by_name[n]['start'].split()) for n in names}
    pg=by_name['postgres']['pid'];start=time.monotonic();load_start=None
    with args.samples.open('x') as samples,args.overhead.open('x') as overhead:
        try:
            while time.monotonic()-start < args.duration:
                proc=subprocess.run(['ps','-axo','pid=,ppid=,pcpu=,rss=,time=,lstart='],capture_output=True,text=True)
                rows=parse_ps(proc.stdout) if proc.returncode==0 else {}
                valid={pid for pid,identity in expected.items() if pid in rows and rows[pid]['start']==identity}
                if load_start is None and load_pid in rows: load_start=rows[load_pid]['start']
                load_valid=load_pid in rows and load_start is not None and rows[load_pid]['start']==load_start
                at=time.strftime('%Y-%m-%dT%H:%M:%SZ',time.gmtime())
                ps=''.join(f"{r['pid']} {r['pcpu']} {r['rss_kib']} {r['cpu_time']}\n" for r in pick(rows,valid).values())
                samples.write(json.dumps({'at_utc':at,'status':proc.returncode,'ps':ps})+'\n');samples.flush()
                db=pick(rows,descendants(rows,pg)) if pg in valid else {}
                def clean(values): return [{k:r[k] for k in ('pid','pcpu','rss_kib','cpu_time')} for r in values.values()]
                overhead.write(json.dumps({'at_utc':at,'ps_status':proc.returncode,'postgres_tree':clean(db),'load_tool':clean(pick(rows,{load_pid}) if load_valid else {}),'load_tool_processes_found':1 if load_valid else 0})+'\n');overhead.flush()
                time.sleep(args.interval)
        except KeyboardInterrupt: pass
    print('Owned process sampling stopped; point samples retained.')

if __name__=='__main__':main()
