import {test,expect,type Page} from '@playwright/test';
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {randomUUID} from 'node:crypto';
const execute=promisify(execFile),portal=process.env.CAX_FULLSTACK_URL!,tool=process.env.CAX_DEMOCTL!;
test.skip(process.env.CAX_SCENARIO_FIXTURE!=='1','Requires an explicitly owned synthetic scenario project.');
async function operator(agency:string,args:string[]){try {const result=await execute(tool,['--agency',agency,...args],{env:process.env});return JSON.parse(result.stdout)}catch {throw new Error('Owned synthetic operator operation failed.')}}
async function scenario(agency:string,name:string,action:string,more:string[]=[]){return operator(agency,['scenario','apply','--name',name,'--action',action,...more]);}
async function refresh(page:Page){const response=page.waitForResponse(r=>new URL(r.url()).pathname==='/api/my-services');await page.getByRole('button',{name:'Refresh statuses'}).click();await response;}
async function request(page:Page,service:string,name:string){await page.getByRole('button',{name:'Request access to '+name}).click();const response=page.waitForResponse(r=>new URL(r.url()).pathname==='/api/services/'+service+'/requests'&&r.request().method()==='POST');await page.getByRole('button',{name:'Confirm request access'}).click();return (await(await response).json()).id as string;}
async function decision(agency:string,id:string,action:string,version:number,more:string[]=[]){return scenario(agency,'governance@1',action,['--request-id',id,'--expected-version',String(version),'--idempotency-key',randomUUID(),...more]);}

test('versioned scenarios preserve consent ownership, reviewer lifecycle, clock separation and isolated recovery',async({page,context})=>{
 for(const agency of ['agency-a','agency-b','agency-c','agency-d'])await scenario(agency,'five-bundle-consent@1','prepare-fixture',['--person','person-a']);
 for(const name of ['five-bundle-consent@1','governance@1','timed-grants@1','stronger-fixture@1','events@1','partial-failure@1'])expect((await operator('agency-a',['scenario','dry-run','--name',name])).version).toBe('1.0.0');
 await scenario('agency-a','stronger-fixture@1','select',['--fixture-issuer',process.env.CAX_SCENARIO_ISSUER!]);
 await page.goto(portal);expect((await(await page.request.get(portal+'/api/catalog')).json()).bundles).toHaveLength(5);
 await page.getByRole('link',{name:'Sign in with Local stronger assurance simulation'}).click();await page.getByLabel('Simulation scenario').selectOption('sufficient');await page.getByRole('button',{name:'Sign in as Person A'}).click();
 for(const name of ['Retirement Services Demo','Health Coverage Demo','FAFSA Application Demo','IRS Tax Records Demo'])await page.getByRole('checkbox',{name:'Select '+name}).check();
 await page.getByRole('button',{name:'Allow selected status checks'}).click();
 const a=await request(page,'retirement','Retirement Services Demo');const b=await request(page,'health','Health Coverage Demo');
 await decision('agency-a',a,'request_information',1);await decision('agency-b',b,'deny',1);
 await page.getByRole('button',{name:'Check request for Retirement Services Demo'}).click();await page.getByRole('button',{name:'Respond at Retirement Services Demo'}).click();await page.getByLabel('Yes').check();await page.getByRole('button',{name:'Submit response'}).click();await expect(page.getByRole('heading',{name:'Response received'})).toBeVisible();
 await scenario('agency-a','events@1','hold');
 const now=Date.now();await decision('agency-a',a,'approve',3,['--starts-at',new Date(now).toISOString(),'--expires-at',new Date(now+600_000).toISOString(),'--review-due-at',new Date(now+300_000).toISOString()]);
 await page.goto(portal+'/my-services');await refresh(page);await expect(page.getByRole('button',{name:'Open Retirement Services Demo'})).toBeVisible();
 await expect.poll(async()=>Number((await operator('agency-a',['scenario','inspect'])).injected_held_attempts)).toBeGreaterThan(0);
 await scenario('agency-a','events@1','replay');
 await expect.poll(async()=>Number((await operator('agency-a',['scenario','inspect'])).injected_replays)).toBeGreaterThan(0);
 const otherBefore=await operator('agency-b',['inspect','--person','person-a']);
 await scenario('agency-a','events@1','hold');await scenario('agency-a','timed-grants@1','advance',['--seconds','601']);
 await refresh(page);await expect(page.getByRole('button',{name:'Open Retirement Services Demo'})).toHaveCount(0);expect((await page.request.get(portal+'/api/session')).status()).toBe(200);expect(Date.now()-now).toBeLessThan(600_000);
 await scenario('agency-b','partial-failure@1','fail');await refresh(page);expect((await operator('agency-a',['scenario','inspect'])).agency_unavailable).toBe(false);await scenario('agency-b','partial-failure@1','restore');
 await scenario('agency-a','events@1','restore');await scenario('agency-a','timed-grants@1','advance',['--seconds','0']);
 const otherAfter=await operator('agency-b',['inspect','--person','person-a']);expect(otherAfter.grant).toEqual(otherBefore.grant);expect(otherAfter.requests).toEqual(otherBefore.requests);
 await page.getByRole('button',{name:'Sign out'}).click();await page.getByRole('link',{name:'Sign in with Local stronger assurance simulation'}).click();await page.getByLabel('Simulation scenario').selectOption('sufficient');await page.getByRole('button',{name:'Sign in as Person B'}).click();await page.getByRole('checkbox',{name:'Select Retirement Services Demo'}).check();await page.getByRole('button',{name:'Allow selected status checks'}).click();await expect(page.getByRole('button',{name:'Open Retirement Services Demo'})).toHaveCount(0);
 const publicProbe=await page.request.get(portal+'/operator/scenarios/v1/inspect');expect(publicProbe.status()).toBe(404);
});
