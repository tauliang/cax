import {test,expect} from '@playwright/test';
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
const execute=promisify(execFile),portal=process.env.CAX_FULLSTACK_URL!;
test.skip(process.env.CAX_TEST_PROVIDER!=='synthetic','Fresh owned synthetic native stack required.');
async function count(agency:'A'|'B',query:string){
 const dsn=new URL(process.env[`CAX_AGENCY_${agency}_DSN`]!);
 try{const result=await execute('psql',['-X','-A','-t','-v','ON_ERROR_STOP=1','-c',query],{env:{...process.env,PGHOST:dsn.hostname,PGPORT:dsn.port,PGDATABASE:dsn.pathname.slice(1),PGUSER:decodeURIComponent(dsn.username),PGPASSWORD:decodeURIComponent(dsn.password)}});return Number(result.stdout.trim());}catch{throw new Error('Owned agency aggregate assertion failed; inspect private local state.');}
}
test('native explicit consent creates private subscriptions and atomic workflow events; withdrawal/logout retire mappings',async({page})=>{
 expect(await count('A','SELECT count(*) FROM subscriptions')).toBe(0);
 await page.goto(portal);await page.getByRole('link',{name:'Sign in with Local stronger assurance simulation'}).click();
 await page.getByLabel('Simulation scenario').selectOption('unknown');await page.getByRole('button',{name:'Sign in as Person A'}).click();await expect(page).toHaveURL(portal+'/my-services');
 expect(await count('A','SELECT count(*) FROM subscriptions')).toBe(0);
 for(const name of ['Retirement Services Demo','Health Coverage Demo'])await page.getByRole('checkbox',{name:'Select '+name}).check();
 await page.getByRole('button',{name:'Allow selected status checks'}).click();
 await expect(page.getByRole('button',{name:'Request access to Retirement Services Demo'})).toBeVisible();
 for(const agency of ['A','B'] as const)expect(await count(agency,"SELECT count(*) FROM subscriptions WHERE NOT retired AND expires_at>clock_timestamp() AND expires_at<=clock_timestamp()+interval '15 minutes'")).toBe(1);
 await page.getByRole('button',{name:'Request access to Retirement Services Demo'}).click();await page.getByRole('button',{name:'Confirm request access'}).click();
 await expect(page.getByRole('button',{name:'Cancel request for Retirement Services Demo'})).toBeVisible();
 expect(await count('A',"SELECT count(*) FROM event_streams WHERE event_type='request-changed' AND version=1")).toBe(1);
 await expect.poll(()=>count('A',"SELECT count(*) FROM event_outbox WHERE state='pending'")).toBe(0);
 expect(await count('A',"SELECT count(*) FROM audit WHERE operation='request_access'")).toBe(1);
 expect(await count('A',"SELECT count(*) FROM event_outbox WHERE payload ?| ARRAY['sub','subject','account_id','request_id','profile','evidence','grant']")).toBe(0);
 const session=await(await page.request.get(portal+'/api/session')).json();
 expect((await page.request.delete(portal+'/api/consents/retirement',{headers:{'X-CSRF-Token':session.csrf_token}})).status()).toBe(204);
 expect(await count('A','SELECT count(*) FROM subscriptions WHERE NOT retired')).toBe(0);
 expect(await count('A','SELECT count(*) FROM event_outbox')).toBe(0);
 expect(await count('B','SELECT count(*) FROM subscriptions WHERE NOT retired')).toBe(1);
 expect((await page.request.post(portal+'/api/logout',{headers:{'X-CSRF-Token':session.csrf_token}})).status()).toBe(204);
 expect(await count('B','SELECT count(*) FROM subscriptions WHERE NOT retired')).toBe(0);
});
