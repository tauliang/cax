import {readFile} from 'node:fs/promises';
import {randomUUID} from 'node:crypto';
import {test,expect,type Page} from '@playwright/test';
const portal=process.env.CAX_FULLSTACK_URL??'http://cax.localhost:32080';
const reviewer=process.env.CAX_REVIEWER_URL??'http://review-agency-a.localhost:32100';
const agency=process.env.CAX_AGENCY_A_PUBLIC_URL??'http://agency-a.localhost:32082';
test.use({trace:'off',screenshot:'off',video:'off'});
test.skip(process.env.CAX_TIMED_GRANTS_E2E!=='1','Requires a fresh owned synthetic stack; never a real provider profile.');
test('wall-clock grants deny cached launches and already-open resources across suspension expiry and revocation',async({page,context})=>{
 test.setTimeout(90000);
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
 async function decision(action:string){return review.evaluate(async({action,key})=>{const s=await(await fetch('/api/reviewer/session')).json();const q=await(await fetch('/api/reviewer/v2/grants')).json();const g=q.items[0];const r=await fetch(`/api/reviewer/v2/grants/${g.account_id}/decision`,{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':s.csrf},body:JSON.stringify({decision:action,expected_version:g.version,idempotency_key:key})});return r.status},{action,key:randomUUID()})}
 async function refresh(p:Page){const result=p.waitForResponse(r=>r.url().endsWith('/api/my-services'));await p.getByRole('button',{name:'Refresh statuses'}).click();await result}
 async function launch(p:Page){await p.getByRole('button',{name:'Open Retirement Services Demo'}).click();await p.getByRole('button',{name:'Confirm launch'}).click();await expect(p.getByRole('heading',{name:'Demonstration resource'})).toBeVisible()}
 async function deniedLaunch(p:Page,opened=false){if(!opened)await p.getByRole('button',{name:'Open Retirement Services Demo'}).click();const r=p.waitForResponse(r=>r.url().endsWith('/api/services/retirement/launch')&&r.request().method()==='POST');await p.getByRole('button',{name:'Confirm launch'}).click();expect((await r).status()).toBe(403)}
 const start=Date.now()+3000,end=start+15000;
 expect(await approve(id,{starts_at:new Date(start).toISOString(),expires_at:new Date(end).toISOString(),review_due_at:new Date(start+1000).toISOString()})).toBe(200);
 await refresh(page);await expect(page.getByText('Wait for activation.')).toBeVisible();expect((await page.request.get(agency+'/resource')).status()).toBe(403);
 await page.waitForTimeout(Math.max(0,start-Date.now()+100));await refresh(page);await launch(page);
 const tile=await context.newPage();await tile.goto(portal);await expect(tile.getByRole('button',{name:'Open Retirement Services Demo'})).toBeVisible();
 expect(await decision('suspend')).toBe(200);await deniedLaunch(tile);expect((await page.reload())?.status()).toBe(403);
 expect(await decision('resume')).toBe(200);await refresh(tile);await launch(tile);
 const expiryTile=await context.newPage();await expiryTile.goto(portal);await expect(expiryTile.getByRole('button',{name:'Open Retirement Services Demo'})).toBeVisible();
 await review.waitForTimeout(Math.max(0,start+1100-Date.now()));expect(await decision('keep')).toBe(200);
 await expiryTile.getByRole('button',{name:'Open Retirement Services Demo'}).click();await expiryTile.waitForTimeout(Math.max(0,end-Date.now()+100));await deniedLaunch(expiryTile,true);expect((await tile.reload())?.status()).toBe(403);expect(await decision('resume')).toBe(409);
 await expiryTile.goto(portal);await refresh(expiryTile);const fresh=await request(expiryTile);expect(await approve(fresh)).toBe(200);await refresh(expiryTile);await launch(expiryTile);
 const revokeTile=await context.newPage();await revokeTile.goto(portal);await expect(revokeTile.getByRole('button',{name:'Open Retirement Services Demo'})).toBeVisible();expect(await decision('revoke')).toBe(200);await deniedLaunch(revokeTile);expect((await expiryTile.reload())?.status()).toBe(403);expect(await decision('resume')).toBe(409);
 await review.getByRole('button',{name:'Load grants and reviews'}).click();await expect(review.getByText(/Grant: revoked/)).toBeVisible();
});
