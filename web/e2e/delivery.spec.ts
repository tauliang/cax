import {test,expect} from '@playwright/test';
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {readFile} from 'node:fs/promises';
const execute=promisify(execFile),portal=process.env.CAX_FULLSTACK_URL!;
test.use({trace:'off',screenshot:'off',video:'off'});
test.skip(process.env.CAX_TEST_PROVIDER!=='synthetic','Owned synthetic native stack required');
async function count(query:string){
 const dsn=new URL(process.env.CAX_AGENCY_A_DSN!);
 try{const result=await execute('psql',['-X','-A','-t','-v','ON_ERROR_STOP=1','-c',query],{env:{...process.env,PGHOST:dsn.hostname,PGPORT:dsn.port,PGDATABASE:dsn.pathname.slice(1),PGUSER:decodeURIComponent(dsn.username),PGPASSWORD:decodeURIComponent(dsn.password)}});return Number(result.stdout.trim());}catch{throw new Error('Owned delivery aggregate check failed');}
}
test('warm cache, reviewer approval and revocation, event delivery, normal interaction and manual refresh',async({page,context})=>{
 await page.goto(portal);await page.getByRole('link',{name:'Sign in with Local stronger assurance simulation'}).click();
 await page.getByLabel('Simulation scenario').selectOption('unknown');await page.getByRole('button',{name:'Sign in as Person A'}).click();await expect(page).toHaveURL(portal+'/my-services');
 await page.getByRole('checkbox',{name:'Select Retirement Services Demo'}).check();
 const consentDone=page.waitForResponse(r=>r.url().endsWith('/api/consents')&&r.request().method()==='POST');await page.getByRole('button',{name:'Allow selected status checks'}).click();expect((await consentDone).status()).toBe(200);
 let request:{id:string};
 if(process.env.CAX_DELIVERY_REUSE_OPEN==='1') {
  const prior=await(await page.request.get(portal+'/api/my-services')).json();
  request={id:prior.statuses.find((item:{service_id:string})=>item.service_id==='retirement').request_ref};
  expect(request.id).toBeTruthy();
 }else{
  await page.getByRole('button',{name:'Request access to Retirement Services Demo'}).click();
  const response=page.waitForResponse(r=>r.url().endsWith('/api/services/retirement/requests')&&r.request().method()==='POST');await page.getByRole('button',{name:'Confirm request access'}).click();request=await(await response).json();
  await expect(page.getByRole('button',{name:'Cancel request for Retirement Services Demo'})).toBeVisible();
 }
 await expect.poll(()=>count('SELECT count(*) FROM event_outbox')).toBe(0);
 const ordinary=async()=>{const result=await page.request.get(portal+'/api/my-services');expect(result.status()).toBe(200);return result.json()};
 const warm=await ordinary();expect(warm.statuses.find((item:{service_id:string})=>item.service_id==='retirement').state).not.toBe('active');
 const review=await context.newPage();const reviewURL=process.env.CAX_REVIEWER_URL ?? 'http://review-agency-a.localhost:37100';await review.goto(reviewURL);
 const credentials=JSON.parse(await readFile(`${process.env.CAX_KEYS_DIR}/agency-a/reviewer.json`,'utf8'));
 try{await review.getByLabel('Reviewer ID').fill(credentials.id);await review.getByLabel('Password').fill(credentials.password)}catch{throw new Error('Private reviewer sign-in failed')};await review.getByRole('button',{name:'Sign in',exact:true}).click();await expect(review.getByRole('heading',{name:'Requests',exact:true})).toBeVisible();
 await expect(review.getByText(request.id,{exact:true})).toBeVisible();
 await review.getByRole('button',{name:'Approve',exact:true}).click();
 await expect(review.getByText('Decision recorded. The request queue has been refreshed.')).toBeVisible();
 await expect.poll(()=>count('SELECT count(*) FROM event_outbox')).toBe(0);
 // No cache-control or forceRefresh flag: this is the cacheable normal API path.
 const fresh=await ordinary();expect(JSON.stringify(fresh)).toContain('active');
 // Explicit browser navigation is also a normal interaction, with no polling.
 await page.goto(portal+'/my-services');await expect(page.getByRole('button',{name:'Open Retirement Services Demo'})).toBeVisible();
 await review.getByRole('button',{name:'Load grants and reviews'}).click();
 await review.getByRole('button',{name:'revoke',exact:true}).click();
 await expect(review.getByText('Grant decision recorded. Refreshing the list.')).toBeVisible();
 await expect.poll(()=>count('SELECT count(*) FROM event_outbox')).toBe(0);
 const revoked=await ordinary();expect(JSON.stringify(revoked)).not.toContain('"state":"active"');
 await page.getByRole('button',{name:'Refresh statuses',exact:true}).click();await expect(page.getByRole('button',{name:'Open Retirement Services Demo'})).toHaveCount(0);
 expect(await count("SELECT count(*) FROM audit WHERE operation IN ('review_approve','grant_revoke')")).toBeGreaterThanOrEqual(1);
 const session=await(await page.request.get(portal+'/api/session')).json();expect((await page.request.post(portal+'/api/logout',{headers:{'X-CSRF-Token':session.csrf_token}})).status()).toBe(204);
});
