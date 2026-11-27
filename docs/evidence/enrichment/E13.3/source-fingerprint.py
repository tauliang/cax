import hashlib,json,os,pathlib,subprocess,sys
root=pathlib.Path(__file__).resolve().parents[4]
raw=subprocess.check_output(['git','ls-files','--cached','--others','--exclude-standard','-z'],cwd=root)
prefixes=('api/','cmd/','internal/','scripts/','tests/','examples/','web/','agency-web/','deploy/','.github/')
singles={'go.mod','go.sum','Makefile','.gitleaks.toml','.dockerignore','.gitignore','docs/evidence/enrichment/E13.3/source-fingerprint.py'}
paths=sorted({os.fsdecode(x) for x in raw.split(b'\0') if x and (os.fsdecode(x).startswith(prefixes) or os.fsdecode(x) in singles)})
entries={}
for name in paths:
 p=root/name
 if p.is_symlink() or not p.is_file(): raise SystemExit('unsafe or missing source input')
 entries[name]=hashlib.sha256(p.read_bytes()).hexdigest()
h=hashlib.sha256()
for name,digest in entries.items():h.update(name.encode()+b'\0'+digest.encode()+b'\n')
result={'base_commit':subprocess.check_output(['git','rev-parse','HEAD'],cwd=root,text=True).strip(),'scope':'tracked and unignored candidate files under api, cmd, internal, scripts, tests, examples, web, agency-web, deploy, .github plus go.mod, go.sum, Makefile, .gitleaks.toml, .dockerignore, .gitignore and this fingerprint helper; excludes other docs/evidence and private or build state','file_count':len(entries),'aggregate_sha256':h.hexdigest()}
pathlib.Path(sys.argv[1]).write_text(json.dumps(result,indent=2)+'\n')
print(json.dumps(result))
