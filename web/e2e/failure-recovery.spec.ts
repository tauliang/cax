import {test,expect,type Page} from '@playwright/test';
import {collectResponseBody,findCanaryNames,privacyRoute,forwardLaunchResponse,summarizeBodyCoverage} from './privacy-scan';
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {readFile,writeFile} from 'node:fs/promises';
import {randomUUID} from 'node:crypto';
const execute=promisify(execFile),root=process.env.CAX_FAILURE_ROOT!,portal=process.env.CAX_FULLSTACK_URL!;
const base=Number(new URL(portal??'http://localhost:39080').port),reviewer=`http://review-agency-a.localhost:${base+20}`;
test.skip(process.env.CAX_TEST_PROVIDER!=='synthetic'||!root,'Fresh owned synthetic supervisor required');
async function control(action:string,service?:string){const r=await execute('python3',[new URL('../../tests/failure/supervisor.py',import.meta.url).pathname,'--root',root,'--action',action,...(service?['--service',service]:[])]);return JSON.parse(r.stdout)}
async function metrics(){const r=await execute('curl',['--silent','--show-error','--fail','--noproxy','*','--cacert',`${root}/keys/public/ca.crt`,'--cert',`${root}/keys/cax/tls.crt`,'--key',`${root}/keys/cax/tls.key`,`https://agency-a.localhost:${base+1362}/internal/v1/delivery-metrics`]);return JSON.parse(r.stdout)}

async function agencyPrivateMarkers(){
 const values:Record<string,string>={upstream_fixture_subject:'person-a'};
 for(const suffix of ['A','B']){const dsn=new URL(process.env[`CAX_AGENCY_${suffix}_DSN`]!);const r=await execute('psql',['-X','-A','-t','-v','ON_ERROR_STOP=1','-c',"SELECT json_agg(json_build_object('subject',subject,'account_id',account_id)) FROM subject_aliases"],{env:{...process.env,PGHOST:dsn.hostname,PGPORT:dsn.port,PGDATABASE:dsn.pathname.slice(1),PGUSER:decodeURIComponent(dsn.username),PGPASSWORD:decodeURIComponent(dsn.password)}});const rows=JSON.parse(r.stdout.trim())??[];for(const [i,row] of rows.entries()){values[`agency_${suffix}_subject_${i}`]=row.subject;values[`agency_${suffix}_account_${i}`]=row.account_id}}
 return values;
}

test('lost event plus active cache denies every protected grant state; owned restart and measured recovery',async({page,context})=>{
 test.skip(process.env.CAX_FAILURE_PROFILE==='logingov-fixture','Separate provider-shaped fixture smoke');
 const observations:any={provider:'synthetic-validated-v1',actual_logingov:'PENDING human MFA and second authorized account',started_at:new Date().toISOString(),states:[],samples:[],dropped_events:0};
 const normalBodies:string[]=[];const pendingBodies:Promise<{ok:boolean,status:number,method:string,route:string}>[]=[];const launchCapture={attempted:0,completed:0,failed:0};
 await context.route(url=>url.origin===portal&&privacyRoute(url.toString())==='launch',async route=>{if(route.request().method()!=='POST'){await route.continue();return}launchCapture.attempted++;try{await forwardLaunchResponse(route,normalBodies);launchCapture.completed++}catch{launchCapture.failed++;await route.abort().catch(()=>{})}});
 context.on('response',r=>{if(r.url().startsWith(portal+'/api/') && !(r.request().method()==='POST'&&privacyRoute(r.url())==='launch'))pendingBodies.push(collectResponseBody(() => r.text(), normalBodies).then(ok=>({ok,status:r.status(),method:r.request().method(),route:privacyRoute(r.url())})))});
 const signIn=async()=>{await page.goto(portal);await page.getByRole('link',{name:'Sign in with Local stronger assurance simulation'}).click();await page.getByLabel('Simulation scenario').selectOption('sufficient');await page.getByRole('button',{name:'Sign in as Person A'}).click();await expect(page).toHaveURL(portal+'/my-services');for(const name of ['Retirement Services Demo','Health Coverage Demo'])await page.getByRole('checkbox',{name:'Select '+name}).check();const done=page.waitForResponse(r=>r.url().endsWith('/api/consents')&&r.request().method()==='POST');await page.getByRole('button',{name:'Allow selected status checks'}).click();expect((await done).status()).toBe(200)};
 await signIn();
 const review=await context.newPage();
 async function reviewLogin(){await review.goto(reviewer);const credential=JSON.parse(await readFile(root+'/keys/agency-a/reviewer.json','utf8'));try{await review.getByLabel('Reviewer ID').fill(credential.id);await review.getByLabel('Password').fill(credential.password)}catch{throw new Error('Private synthetic reviewer login failed')};await review.getByRole('button',{name:'Sign in',exact:true}).click();await expect(review.getByRole('heading',{name:'Requests',exact:true})).toBeVisible()}
 async function decision(action:string){return review.evaluate(async({action,key})=>{const s=await(await fetch('/api/reviewer/session')).json(),q=await(await fetch('/api/reviewer/v2/grants',{headers:{'X-CSRF-Token':s.csrf}})).json(),g=q.items[0];return (await fetch(`/api/reviewer/v2/grants/${g.account_id}/decision`,{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':s.csrf},body:JSON.stringify({decision:action,expected_version:g.version,idempotency_key:key})})).status},{action,key:randomUUID()})}
 async function refresh(p=page){await p.goto(portal+'/my-services');const r=p.waitForResponse(r=>r.url().endsWith('/api/my-services'));await p.getByRole('button',{name:'Refresh statuses',exact:true}).click();await r}
 async function approve(duration?:number){await refresh();const retry=page.getByRole('button',{name:'Retry same request for Retirement Services Demo'});if(await retry.isVisible()){const recovered=page.waitForResponse(r=>r.url().endsWith('/api/services/retirement/requests')&&r.request().method()==='POST');await retry.click();expect((await(await recovered).json()).state).toBe('approved')}await page.getByRole('button',{name:'Request access to Retirement Services Demo'}).click();const response=page.waitForResponse(r=>r.url().endsWith('/api/services/retirement/requests')&&r.request().method()==='POST');await page.getByRole('button',{name:'Confirm request access'}).click();const id=(await(await response).json()).id;const start=Date.now()-1000,end=Date.now()+(duration??120000);const status=await review.evaluate(async({id,start,end,key})=>{const s=await(await fetch('/api/reviewer/session')).json();return(await fetch(`/api/reviewer/v2/requests/${id}/decision`,{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':s.csrf},body:JSON.stringify({decision:'approve',prompt:'',expected_version:1,idempotency_key:key,schedule:{starts_at:new Date(start).toISOString(),expires_at:new Date(end).toISOString(),review_due_at:new Date(end-1000).toISOString()}})})).status},{id,start,end,key:randomUUID()});expect(status).toBe(200);return end}
 async function launch(p:Page){await p.getByRole('button',{name:'Open Retirement Services Demo'}).click();await p.getByRole('button',{name:'Confirm launch'}).click();await expect(p.getByRole('heading',{name:'Demonstration resource'})).toBeVisible()}
 async function normal(){const r=await page.request.get(portal+'/api/my-services');expect(r.status()).toBe(200);const data=await r.json();normalBodies.push(JSON.stringify(data));return data}
 // Restart only A before opening resources; its persistent grant database survives.
 await control('hold-delivery');await reviewLogin();await approve();
 const heldBefore=await control('snapshot');expect(heldBefore.agencies.A.pending).toBeGreaterThan(0);
 for(const state of ['suspended','revoked','expired']){
  console.log('Combined lost-event denial:',state);
  let expiry=0;
  if(state==='revoked')expect(await decision('resume')).toBe(200);
  if(state==='expired')expiry=await approve(5000);
  await refresh();const warm=await normal();expect(warm.statuses.find((s:any)=>s.service_id==='retirement').state).toBe('active');
  const opened=await context.newPage();await opened.goto(portal+'/my-services');await launch(opened);
  const tile=await context.newPage();await tile.goto(portal+'/my-services');await expect(tile.getByRole('button',{name:'Open Retirement Services Demo'})).toBeVisible();
  await tile.getByRole('button',{name:'Open Retirement Services Demo'}).click();
  if(state==='expired'){
   await page.waitForTimeout(Math.max(0,expiry-Date.now()+100));
   // Lazy materialization on a real protected read emits the expiration event.
   expect((await opened.reload())?.status()).toBe(403);
  }else expect(await decision(state==='suspended'?'suspend':'revoke')).toBe(200);
  const queued=await control('snapshot');expect(queued.agencies.A.pending).toBeGreaterThan(0);
  expect((await control('drop-one-event')).explicitly_dropped).toBe(1);observations.dropped_events++;
  const afterDrop=await control('snapshot');expect(afterDrop.agencies.A.pending).toBe(queued.agencies.A.pending-1);
  // Browser still holds the active display/confirmation from before the lost event.
  await expect(tile.getByRole('button',{name:'Confirm launch'})).toBeVisible();
  if(state!=='expired')expect((await normal()).statuses.find((s:any)=>s.service_id==='retirement').state).toBe('active');
  const denial=tile.waitForResponse(r=>r.url().endsWith('/api/services/retirement/launch')&&r.request().method()==='POST');await tile.getByRole('button',{name:'Confirm launch'}).click();expect((await denial).status()).toBe(403);
  expect((await opened.reload())?.status()).toBe(403);
  observations.states.push({state,queued_before_drop:queued.agencies.A.pending,explicitly_dropped:1,next_launch:403,already_open_resource:403,cached_active_before:true,server_cache_expires_at_grant_boundary:state==='expired'});
  await tile.close();await opened.close();
 }
 // Recover surviving valid events through the real worker, with no manual ACK.
 console.log('Recover surviving events and test independent outage');
 const recoveryStart=Date.now();await control('release-delivery');await expect.poll(async()=>(await control('snapshot')).agencies.A.pending).toBe(0);observations.initial_drain_ms=Date.now()-recoveryStart;
 // One service failure is not an eligibility denial and does not stop its siblings.
 const beforeStop=await control('snapshot');await control('stop','agency-a');const healthy=await page.request.get(portal+'/api/my-services',{headers:{'Cache-Control':'no-cache'}});expect(healthy.status()).toBe(200);const unavailable=await healthy.json();expect(unavailable.statuses.find((s:any)=>s.service_id==='retirement')).toMatchObject({state:'unavailable',effect:'indeterminate'});expect(unavailable.statuses.find((s:any)=>s.service_id==='health').effect).not.toBe('indeterminate');const duringStop=await control('snapshot');for(const name of ['cax','gateway','agency-b','agency-c','agency-d'])expect(duringStop.processes.find((p:any)=>p.name===name).pid).toBe(beforeStop.processes.find((p:any)=>p.name===name).pid);
 await control('start','agency-a');await reviewLogin();observations.agency_outage={failed_dependency:'unavailable/indeterminate',healthy_b:true,sibling_pids_unchanged:true};
 // Warm a new grant, then hold delivery for a fixed 20-cycle workload.
 console.log('Fixed workload:20 cycles');
 await approve();await expect.poll(async()=>(await control('snapshot')).agencies.A.pending).toBe(0);await control('hold-delivery');await reviewLogin();
 const begin=await control('snapshot'),metricBegin=await metrics();observations.samples.push(begin);const started=Date.now();let completed=0,failures=0;const queueDepths:number[]=[];
 for(let i=0;i<20;i++){
  await page.waitForTimeout(Math.max(0,started+i*250-Date.now()));
  for(const action of ['suspend','resume']){const code=await decision(action);if(code===200)completed++;else failures++;expect(code).toBe(200)}
  const result=await page.request.get(portal+'/api/my-services',{headers:{'Cache-Control':'no-cache'}});expect(result.status()).toBe(200);
  const sample=await control('snapshot');observations.samples.push(sample);queueDepths.push(sample.agencies.A.pending);
 }
 await page.waitForTimeout(Math.max(0,started+5000-Date.now()));const heldEnd=await control('snapshot');observations.samples.push(heldEnd);expect(heldEnd.agencies.A.pending).toBe(40);const release=Date.now();await control('release-delivery');await expect.poll(async()=>(await control('snapshot')).agencies.A.pending,{timeout:15000}).toBe(0);const drainedAt=Date.now(),end=await control('snapshot'),metricEnd=await metrics();observations.samples.push(end);
 expect(end.agencies.A.audit-begin.agencies.A.audit).toBe(40);expect(metricEnd.delivered-metricBegin.delivered).toBe(heldEnd.agencies.A.pending);expect(metricEnd.failed-metricBegin.failed).toBe(0);
 observations.workload={cycles:20,scheduled_status_calls:20,completed_status_calls:20,scheduled_transitions:40,completed_transitions:completed,failed_transitions:failures,concurrency:1,cycle_period_ms:250,scheduled_hold_ms:5000,start_at:new Date(started).toISOString(),release_at:new Date(release).toISOString(),drained_at:new Date(drainedAt).toISOString(),actual_hold_ms:release-started,recovery_ms:drainedAt-release,queue_max_observed:Math.max(...queueDepths),oldest_enqueue_to_release_seconds:heldEnd.agencies.A.oldest_age_seconds,lag_observation:'oldest queued event age at release plus sampled drain duration; not exact per-event ACK latency',metrics_before:metricBegin,metrics_after:metricEnd,decision_counts:Object.fromEntries(['A','B','C','D'].map(k=>[k,end.agencies[k].decisions-begin.agencies[k].decisions])),audit_transitions:end.agencies.A.audit-begin.agencies.A.audit};
 // Current introspection is required for every already-open resource request.
 console.log('Native introspection partition and restart');
 await refresh();await launch(page);await control('stop','gateway');const partitionStart=Date.now();expect((await page.reload())?.status()).toBe(503);observations.gateway_partition={resource:503,observed_ms:Date.now()-partitionStart};await control('start','gateway');expect((await page.reload())?.status()).toBe(403);
 // CAX restart loses its transient context and cannot resurrect the old session.
 await control('stop','cax');await control('start','cax');const oldSession=await(await page.request.get(portal+'/api/session')).json();expect(oldSession.authenticated).toBe(false);observations.restart={gateway_old_resource:403,cax_old_session_authenticated:false,agency_db_retained:true};
 await signIn();
 // Canary ingress uses the real CAX parser; bodies must be rejected and never echoed.
 const markers=Object.fromEntries(['subject','token','profile','evidence','stable_join_key'].map(k=>[k,'canary-'+randomUUID()]));
 const sess=await(await page.request.get(portal+'/api/session')).json();const rejected=await page.request.post(portal+'/api/consents',{headers:{'X-CSRF-Token':sess.csrf_token},data:{service_ids:['retirement'],...markers}});expect(rejected.status()).toBe(400);normalBodies.push(await rejected.text());
 const storage=await context.storageState();const sessionStorage=await page.evaluate(()=>JSON.stringify(window.sessionStorage));const logs=await Promise.all(['cax','gateway','agency-a','agency-b','agency-c','agency-d','fixture-idp'].map(n=>readFile(`${root}/${n}.log`,'utf8')));const bodyCoverage=summarizeBodyCoverage(await Promise.all(pendingBodies));expect(bodyCoverage.unreadable_by_type, 'Privacy scan could not read response bodies').toEqual({});expect(launchCapture.attempted).toBeGreaterThan(0);expect(launchCapture.completed).toBe(launchCapture.attempted);expect(launchCapture.failed).toBe(0);
 const actualPrivate=await agencyPrivateMarkers();const scanned=JSON.stringify({normalBodies,storage,sessionStorage,logs,observations});const hits=findCanaryNames([scanned],{...markers,...actualPrivate});expect(hits).toEqual([]);
 observations.privacy={ingress:'synthetic subject/token/profile/evidence/stable-key fields sent to real CAX API; rejected400',scanned:['browser CAX API response bodies (launch bytes captured by one forward-only route fetch before navigation)','explicitly collected APIRequestContext bodies only','browser cookies/localStorage/sessionStorage','seven owned application logs','aggregate test report before serialization'],browser_response_coverage:bodyCoverage,forwarded_launch_responses:launchCapture,api_request_context_scope:'only bodies explicitly collected by this test; not all APIRequestContext traffic',injection_request_body_excluded:true,actual_fixture_subject_and_agency_aliases_scanned:Object.keys(actualPrivate).length,marker_matches:hits.length,actual_ingress_and_common_telemetry:'not deployed; PENDING',artifacts:'trace/screenshot/video off; only aggregate report retained'};
 observations.finished_at=new Date().toISOString();await writeFile(root+'/failure-observations.json',JSON.stringify(observations,null,2)+'\n');
});


test('Login.gov-profile fixture is explicitly separate from actual human provider evidence',async({page,context})=>{
 test.skip(process.env.CAX_FAILURE_PROFILE!=='logingov-fixture','Only the owned Login.gov-profile fixture');
 await page.goto(portal);await page.getByRole('link',{name:'Sign in with Login.gov sandbox'}).click();
 await page.getByRole('button',{name:'Sign in as Person A'}).click();await expect(page).toHaveURL(portal+'/my-services');
 for(const name of ['Retirement Services Demo','Health Coverage Demo'])await page.getByRole('checkbox',{name:'Select '+name}).check();
 const consent=page.waitForResponse(r=>r.url().endsWith('/api/consents')&&r.request().method()==='POST');await page.getByRole('button',{name:'Allow selected status checks'}).click();
 const consentResponse = await consent;
 expect(consentResponse.status()).toBe(200);
 const consentBody = await consentResponse.text();
 await control('stop','agency-a');const result=await page.request.get(portal+'/api/my-services',{headers:{'Cache-Control':'no-cache'}});const outageBody=await result.text();const data=JSON.parse(outageBody);expect(data.statuses.find((s:any)=>s.service_id==='retirement')).toMatchObject({state:'unavailable',effect:'indeterminate'});expect(data.statuses.find((s:any)=>s.service_id==='health').effect).not.toBe('indeterminate');await control('start','agency-a');
 const recoveredBody=await(await page.request.get(portal+'/api/my-services',{headers:{'Cache-Control':'no-cache'}})).text();const recovered=JSON.parse(recoveredBody);expect(recovered.statuses.find((s:any)=>s.service_id==='retirement').effect).not.toBe('indeterminate');

 const markers = Object.fromEntries(['subject','token','profile','evidence','stable_join_key'].map(key => [key, `canary-${randomUUID()}`]));
 const session = await page.request.get(portal+'/api/session');
 expect(session.status()).toBe(200);
 const sessionBody = await session.text();
 const { csrf_token } = JSON.parse(sessionBody);
 const rejected = await page.request.post(portal+'/api/consents', {
  headers: { 'X-CSRF-Token': csrf_token }, data: { service_ids: ['retirement'], ...markers },
 });
 expect(rejected.status()).toBe(400);
 const surfaces = [consentBody, sessionBody, await rejected.text(), outageBody, recoveredBody,
  JSON.stringify(await context.storageState()), await page.evaluate(() => JSON.stringify(sessionStorage)),
  await page.locator('main').innerText(), JSON.stringify(await metrics())];
 const privateMarkers = await agencyPrivateMarkers();
 expect(Object.keys(privateMarkers).some(key => key.startsWith('agency_A_subject_'))).toBe(true);
 expect(findCanaryNames([markers.subject], markers)).toEqual(['subject']);
 await page.getByRole('button', { name: 'Sign out', exact: true }).click();
 await expect(page.getByRole('link', { name: 'Sign in with Login.gov sandbox' })).toBeVisible();
 await page.goto(portal+'/#explore');
 await page.goBack();
 await expect(page).toHaveURL(portal+'/my-services');
 await expect(page.getByRole('link', { name: 'Sign in with Login.gov sandbox' })).toBeVisible();
 await expect(page.getByRole('button', { name: 'Disconnect Retirement Services Demo', exact: true })).toHaveCount(0);
 const anonymous = await page.request.get(portal+'/api/my-services');
 expect(anonymous.status()).toBe(401);
 surfaces.push(await anonymous.text(), await page.locator('main').innerText());
 for (const service of ['cax','gateway','agency-a','agency-b','agency-c','agency-d','fixture-idp']) {
  surfaces.push(await readFile(`${root}/${service}.log`, 'utf8'));
 }
 expect(findCanaryNames(surfaces, { ...markers, ...privateMarkers })).toEqual([]);
 await writeFile(root+'/fixture-smoke.json',JSON.stringify({provider:'Login.gov-profile local fixture',human_mfa:false,actual_provider_traffic:false,synthetic_agency_outage_and_recovery:true,privacy:{surface_count:surfaces.length,api_responses:['browser consent','session','rejected consent','unavailable dashboard','recovered dashboard','signed-out dashboard'],marker_matches:0,scanner_positive_control:true,raw_artifacts:false},date:new Date().toISOString()},null,2)+'\n');
});
