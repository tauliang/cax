import {readFile,realpath,lstat} from 'node:fs/promises';
import {execFile} from 'node:child_process';
import {dirname,join} from 'node:path';
import {promisify} from 'node:util';
import {randomUUID} from 'node:crypto';
import {test,expect,type Page,type Response} from '@playwright/test';
const portal=process.env.CAX_FULLSTACK_URL??'http://cax.localhost:32080';
const reviewer=process.env.CAX_REVIEWER_URL??'http://review-agency-a.localhost:32100';
const agency=process.env.CAX_AGENCY_A_PUBLIC_URL??'http://agency-a.localhost:32082';
test.use({trace:'off',screenshot:'off',video:'off'});
test.skip(process.env.CAX_TIMED_GRANTS_E2E!=='1','Requires a fresh owned synthetic stack; never a real provider profile.');
const execute=promisify(execFile);

// This test-only observer is restricted to the signed, owned local fixture.
// Credentials stay in their private files or child environment, never output.
async function fixtureDeliveryObserver(targets={portal,reviewer,agency,env:process.env}){
 const {portal,reviewer,agency,env}=targets,keys=env.CAX_KEYS_DIR,config=env.CAX_CONFIG_FILE,dsn=env.CAX_AGENCY_A_DSN;
 if(!keys||!config||!dsn||env.CAX_MODE!=='local'||env.CAX_ALLOW_FIXTURE!=='true')throw new Error('Owned synthetic fixture required');
 try{
  const root=dirname(keys);
  const owned=async(path:string,kind:'file'|'directory',privateMode=false)=>{const info=await lstat(path);if(await realpath(path)!==path||info.uid!==process.getuid?.()||(privateMode&&(info.mode&0o077)!==0)||(kind==='file'?!info.isFile():!info.isDirectory()))throw new Error();};
  await owned(root,'directory',true);await owned(keys,'directory',true);
  if(keys!==join(root,'keys')||config!==join(root,'config.jws'))throw new Error();
  for(const path of [config,join(root,'bin/devsetup'),join(keys,'public/config-signing.jwk'),join(keys,'public/ca.crt'),join(keys,'cax/tls.crt'),join(keys,'cax/tls.key')])await owned(path,'file');
  const assignments=async(path:string)=>{await owned(path,'file',true);const values:Record<string,string>={};for(const line of (await readFile(path,'utf8')).split('\n')){if(!line)continue;const m=/^(?:export )?([A-Z][A-Z0-9_]*)=('(?:[^']|'"'"')*')$/.exec(line);if(!m||Object.hasOwn(values,m[1]))throw new Error();values[m[1]]=m[2].slice(1,-1).replaceAll(`'"'"'`,`'`);}return values;};
  const local=await assignments(join(root,'local.env')),databaseEnv=await assignments(join(root,'database.env'));
  for(const name of ['CAX_MODE','CAX_ALLOW_FIXTURE','CAX_KEYS_DIR','CAX_CONFIG_FILE','CAX_CONFIG_SIGNER','CAX_FULLSTACK_URL','CAX_AGENCY_A_PUBLIC_URL'])if(env[name]!==local[name])throw new Error();
  if(databaseEnv.CAX_AGENCY_A_DSN!==dsn||local.CAX_CONFIG_SIGNER!==join(keys,'public/config-signing.jwk'))throw new Error();
  const {stdout}=await execute(join(root,'bin/devsetup'),['--inspect-local','--keys-dir',keys,'--manifest-file',config],{env:{PATH:env.PATH??''},timeout:5000});
  if(JSON.parse(stdout).profile!=='fixture')throw new Error();
  const parts=(await readFile(config,'utf8')).split('.');if(parts.length!==3)throw new Error();
  const manifest=JSON.parse(Buffer.from(parts[1],'base64url').toString()),issuer=new URL(manifest.csp_id==='logingov'?manifest.upstream?.issuer:manifest.idme_issuer);
  if(manifest.mode!=='local'||!['localhost','127.0.0.1'].includes(issuer.hostname)&&!issuer.hostname.endsWith('.localhost'))throw new Error();
  const agencyA=manifest.agencies.filter((entry:{id:string})=>entry.id==='agency-a');if(agencyA.length!==1)throw new Error();
  const canonical=(value:string)=>{const parsed=new URL(value);if(parsed.origin!==value||parsed.username||parsed.password||!parsed.port)throw new Error();return parsed;};
  const origin=canonical(portal),publicAgency=canonical(agency),reviewerOrigin=canonical(reviewer),metrics=canonical(agencyA[0].internal_url),database=new URL(dsn);
  if(portal!==manifest.portal_url||portal!==local.CAX_FULLSTACK_URL||agency!==agencyA[0].public_url||agency!==local.CAX_AGENCY_A_PUBLIC_URL||reviewer!==agencyA[0].reviewer_url||origin.protocol!=='http:'||origin.hostname!=='cax.localhost'||publicAgency.protocol!=='http:'||reviewerOrigin.protocol!=='http:'||metrics.protocol!=='https:'||metrics.hostname!=='agency-a.localhost'||database.hostname!=='127.0.0.1'||!database.port)throw new Error();
  const pgEnv={PATH:env.PATH??'',PGHOST:database.hostname,PGPORT:database.port,PGDATABASE:decodeURIComponent(database.pathname.slice(1)),PGUSER:decodeURIComponent(database.username),PGPASSWORD:decodeURIComponent(database.password),PGSSLMODE:'disable'};
  const metricPort=metrics.port;
  const pending=async()=>{try{const r=await execute('psql',['-X','-A','-t','-v','ON_ERROR_STOP=1','-c',"SELECT (SELECT count(*) FROM event_outbox),(SELECT count(*) FROM event_deadletters)"],{env:pgEnv,timeout:5000});const m=/^(\d+)\|(\d+)$/.exec(r.stdout.trim());if(!m)throw new Error();return {pending:Number(m[1]),dead:Number(m[2])};}catch{throw new Error('Synthetic event outbox observation failed');}};
  const delivered=async()=>{try{const r=await execute('curl',['--disable','--silent','--show-error','--fail','--noproxy','*','--resolve',`agency-a.localhost:${metricPort}:127.0.0.1`,'--cacert',join(keys,'public/ca.crt'),'--cert',join(keys,'cax/tls.crt'),'--key',join(keys,'cax/tls.key'),`${metrics.origin}/internal/v1/delivery-metrics`],{env:{PATH:env.PATH??''},timeout:5000});const n=JSON.parse(r.stdout).delivered;if(!Number.isSafeInteger(n)||n<0)throw new Error();return n as number;}catch{throw new Error('Synthetic delivery metrics observation failed');}};
  const drain=async()=>{await expect.poll(pending,{timeout:5000,intervals:[25,50,100,200],message:'Previously committed synthetic events did not drain'}).toEqual({pending:0,dead:0});};
  const settle=async(action:()=>Promise<number>)=>{await drain();const before=await delivered(),result=await action();if(result!==200)return result;await expect.poll(async()=>{const n=await delivered(),state=await pending();return n>before&&state.pending===0&&state.dead===0;},{timeout:5000,intervals:[25,50,100,200],message:'Committed synthetic event was not acknowledged and drained'}).toBe(true);return result;};
  return {drain,settle};
 }catch{throw new Error('Owned synthetic fixture verification failed');}
}

test('wall-clock grants deny cached launches and already-open resources across suspension expiry and revocation',async({page,context})=>{
 test.setTimeout(90000);
 // Exercise the same guard with mixed project values before any browser or observer traffic.
 const delivery=await fixtureDeliveryObserver();
 const original={portal,reviewer,agency,env:process.env},keys=process.env.CAX_KEYS_DIR!,config=process.env.CAX_CONFIG_FILE!,dsn=process.env.CAX_AGENCY_A_DSN!;
 const otherPort=(value:string)=>{const u=new URL(value),n=Number(u.port);u.port=String(n===65535?n-1:n+1);return u.toString().replace(/\/$/,'');};
 const mismatches=[{...original,portal:otherPort(portal)},{...original,reviewer:otherPort(reviewer)},{...original,agency:otherPort(agency)},
  {...original,env:{...process.env,CAX_AGENCY_A_DSN:otherPort(dsn)}},{...original,env:{...process.env,CAX_CONFIG_SIGNER:join(dirname(keys),'other-signer')}},
  {...original,env:{...process.env,CAX_KEYS_DIR:keys+'/../keys'}},{...original,env:{...process.env,CAX_CONFIG_FILE:config+'.other'}}];
 for(const mismatch of mismatches)await expect(fixtureDeliveryObserver(mismatch)).rejects.toThrow();
 await page.goto(portal);await page.getByRole('link',{name:'Sign in with Login.gov sandbox'}).click();await page.getByRole('button',{name:'Sign in as Person A'}).click();await page.getByRole('checkbox',{name:'Select Retirement Services Demo'}).check();await page.getByRole('button',{name:'Allow selected status checks'}).click();
 async function request(p:Page){
  const retry=p.getByRole('button',{name:'Retry same request for Retirement Services Demo'});
  if(await retry.isVisible()){const recovered=p.waitForResponse(r=>r.url().endsWith('/api/services/retirement/requests')&&r.request().method()==='POST');await retry.click();expect((await(await recovered).json()).state).toBe('approved');}
 await p.getByRole('button',{name:'Request access to Retirement Services Demo'}).click();const response=p.waitForResponse(r=>r.url().endsWith('/api/services/retirement/requests')&&r.request().method()==='POST');await p.getByRole('button',{name:'Confirm request access'}).click();return (await (await response).json()).id as string;}
 const id=await request(page);const review=await context.newPage();await review.goto(reviewer);
 const credential=JSON.parse(await readFile(`${process.env.CAX_KEYS_DIR}/agency-a/reviewer.json`,'utf8'));
 try{await review.getByLabel('Reviewer ID').fill(credential.id);await review.getByLabel('Password').fill(credential.password)}catch{throw new Error('Synthetic reviewer sign-in entry failed')}
 await review.getByRole('button',{name:'Sign in'}).click();await expect(review.getByRole('heading',{name:'Requests',exact:true})).toBeVisible();
 async function approve(requestID:string,schedule?:{starts_at:string;expires_at:string;review_due_at:string}){return review.evaluate(async({requestID,schedule,key})=>{const s=await (await fetch('/api/reviewer/session')).json();const r=await fetch(`/api/reviewer/v2/requests/${requestID}/decision`,{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':s.csrf},body:JSON.stringify({decision:'approve',prompt:'',expected_version:1,idempotency_key:key,schedule})});return r.status},{requestID,schedule,key:randomUUID()})}
 async function decision(action:string){return review.evaluate(async({action,key})=>{const s=await(await fetch('/api/reviewer/session')).json();const q=await(await fetch('/api/reviewer/v2/grants',{headers:{'X-CSRF-Token':s.csrf}})).json();const g=q.items[0];const r=await fetch(`/api/reviewer/v2/grants/${g.account_id}/decision`,{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':s.csrf},body:JSON.stringify({decision:action,expected_version:g.version,idempotency_key:key})});return r.status},{action,key:randomUUID()})}
 async function refresh(p:Page){const result=p.waitForResponse(r=>r.url().endsWith('/api/my-services'));await p.getByRole('button',{name:'Refresh statuses'}).click();await result}
 async function launch(p:Page){
  const started=Date.now(),observed:Array<{role:string;path:string;method:string;status:number;code?:string;elapsed_ms:number}>=[],reads:Array<Promise<void>>=[];
  const observe=(r:Response)=>{const u=new URL(r.url()),path=u.pathname;if(!['/api/services/retirement/launch','/launch/retirement','/launch/start','/launch/complete','/resource'].includes(path))return;const item={role:u.origin===portal?'portal':u.origin===agency?'agency':'other',path,method:r.request().method(),status:r.status(),elapsed_ms:Date.now()-started} as typeof observed[number];observed.push(item);if(item.status>=400&&(r.headers()['content-type']??'').includes('json'))reads.push(r.json().then(v=>{if(['invalid_request','forbidden','session_expired','unavailable','conflict','not_found','agency_unavailable','verification_recovery_required'].includes(v?.code))item.code=v.code;}).catch(()=>{}));};
  p.on('response',observe);
  try{await p.getByRole('button',{name:'Open Retirement Services Demo'}).click();const pending=p.waitForResponse(r=>r.url().endsWith('/api/services/retirement/launch')&&r.request().method()==='POST');await p.getByRole('button',{name:'Confirm launch'}).click();expect((await pending).status()).toBe(200);await expect(p.getByRole('heading',{name:'Demonstration resource'})).toBeVisible();}
  catch(error){await Promise.allSettled(reads);console.log('TIMED_JOURNEY_HTTP '+JSON.stringify(observed));throw error;}
  finally{p.off('response',observe);}
 }
 async function deniedLaunch(p:Page,opened=false){if(!opened)await p.getByRole('button',{name:'Open Retirement Services Demo'}).click();const r=p.waitForResponse(r=>r.url().endsWith('/api/services/retirement/launch')&&r.request().method()==='POST');await p.getByRole('button',{name:'Confirm launch'}).click();expect((await r).status()).toBe(403)}
 let start=0,end=0,reviewDue=0;
 expect(await delivery.settle(()=>{start=Date.now()+3000;end=start+15000;reviewDue=start+8000;return approve(id,{starts_at:new Date(start).toISOString(),expires_at:new Date(end).toISOString(),review_due_at:new Date(reviewDue).toISOString()})})).toBe(200);
 await refresh(page);await expect(page.getByText('Wait for activation.')).toBeVisible();expect((await page.request.get(agency+'/resource')).status()).toBe(403);
 await page.waitForTimeout(Math.max(0,start-Date.now()+100));await refresh(page);await delivery.drain();await launch(page);
 const activationLaunchAt=Date.now();expect(activationLaunchAt,'Activation launch must finish before scheduled review').toBeLessThan(reviewDue);
 const tile=await context.newPage();await tile.goto(portal);await expect(tile.getByRole('button',{name:'Open Retirement Services Demo'})).toBeVisible();
 expect(await decision('suspend')).toBe(200);await deniedLaunch(tile);expect((await page.reload())?.status()).toBe(403);
 expect(await delivery.settle(()=>decision('resume'))).toBe(200);await refresh(tile);await delivery.drain();expect(Date.now(),'Resume launch must start before scheduled review').toBeLessThan(reviewDue);await launch(tile);
 const resumedLaunchAt=Date.now();expect(resumedLaunchAt,'Resume launch must finish before scheduled review').toBeLessThan(reviewDue);
 const expiryTile=await context.newPage();await expiryTile.goto(portal);await expect(expiryTile.getByRole('button',{name:'Open Retirement Services Demo'})).toBeVisible();
 await review.waitForTimeout(Math.max(0,reviewDue-Date.now()+100));expect(Date.now(),'Review must be due before keep').toBeGreaterThanOrEqual(reviewDue);expect(await decision('keep')).toBe(200);
 console.log('TIMED_PHASES '+JSON.stringify({activation_launch_ms:activationLaunchAt-start,resume_launch_ms:resumedLaunchAt-start,review_due_ms:reviewDue-start,keep_ms:Date.now()-start,expiry_ms:end-start}));
 await expiryTile.getByRole('button',{name:'Open Retirement Services Demo'}).click();await expiryTile.waitForTimeout(Math.max(0,end-Date.now()+100));await deniedLaunch(expiryTile,true);expect((await tile.reload())?.status()).toBe(403);expect(await decision('resume')).toBe(409);
 await expiryTile.goto(portal);await refresh(expiryTile);const fresh=await request(expiryTile);expect(await delivery.settle(()=>approve(fresh))).toBe(200);await refresh(expiryTile);await delivery.drain();await launch(expiryTile);
 const revokeTile=await context.newPage();await revokeTile.goto(portal);await expect(revokeTile.getByRole('button',{name:'Open Retirement Services Demo'})).toBeVisible();expect(await decision('revoke')).toBe(200);await deniedLaunch(revokeTile);expect((await expiryTile.reload())?.status()).toBe(403);expect(await decision('resume')).toBe(409);
 await review.getByRole('button',{name:'Load grants and reviews'}).click();await expect(review.getByText(/Grant: revoked/)).toBeVisible();
});
