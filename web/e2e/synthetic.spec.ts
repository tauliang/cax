import {test,expect,type Page} from '@playwright/test';
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {resolve} from 'node:path';
const execute=promisify(execFile),portal=process.env.CAX_FULLSTACK_URL!;
const retirement='Retirement Services Demo',health='Health Coverage Demo';
test.skip(process.env.CAX_TEST_PROVIDER!=='synthetic','Requires a fresh owned synthetic native stack.');
test.describe.configure({mode:'serial'});
async function operator(args:string[]){try{return await execute(process.env.CAX_DEMOCTL??resolve('../bin/democtl'),args,{env:process.env});}catch{throw new Error('Local agency operator command failed; inspect private logs.');}}
test.beforeAll(async()=>{for(const agency of ['agency-a','agency-b'])await operator(['--agency',agency,'enroll','--person','person-a','--state','active']);});
async function signin(page:Page,scenario='unknown'){
 await page.goto(portal);await page.getByRole('link',{name:'Sign in with Local stronger assurance simulation'}).click();
 await expect(page.getByRole('heading',{name:'Local stronger assurance simulation'})).toBeVisible();
 await expect(page.getByText(/Profile synthetic-validated-v1; evidence provenance synthetic:fixture/)).toBeVisible();
 expect(new URL(page.url()).pathname).toBe('/synthetic/authorize');
 await page.getByLabel('Simulation scenario').selectOption(scenario);await page.getByRole('button',{name:'Sign in as Person A'}).click();
 await expect(page).toHaveURL(portal+'/my-services');
 for(const name of [retirement,health])await page.getByRole('checkbox',{name:'Select '+name}).check();
 await page.getByRole('button',{name:'Allow selected status checks'}).click();
 await expect(page.getByRole('button',{name:'Open '+retirement})).toBeVisible();
}
async function challenge(page:Page){
 await page.getByRole('button',{name:'Open '+retirement}).click();await page.getByRole('button',{name:'Confirm launch',exact:true}).click();
 await expect(page.getByRole('button',{name:'Continue verification'})).toBeVisible();await page.getByRole('button',{name:'Continue verification'}).click();
 await expect(page.getByRole('heading',{name:'Local stronger assurance simulation'})).toBeVisible();
}
test('native step-up obtains fresh agency decision and requires explicit reconfirmation',async({page})=>{
 let launches=0;page.on('request',r=>{if(new URL(r.url()).pathname==='/api/services/retirement/launch'&&r.method()==='POST')launches++;});
 await signin(page);await challenge(page);expect(launches).toBe(1);
 await page.getByLabel('Simulation scenario').selectOption('stepup');await page.getByRole('button',{name:'Sign in as Person A'}).click();
 await expect(page.getByText(/Review and confirm your transaction separately/)).toBeVisible();expect(launches).toBe(1);
 const session=await (await page.request.get(portal+'/api/session')).text();expect(session).not.toMatch(/synthetic:fixture|auth_time|verified_at|provenance|assurance/);
 await page.getByRole('button',{name:'Open '+retirement}).click();await expect(page.getByRole('button',{name:'Confirm launch',exact:true})).toBeVisible();expect(launches).toBe(1);
 await page.getByRole('button',{name:'Confirm launch',exact:true}).click();await expect(page).toHaveURL(url=>url.origin===process.env.CAX_AGENCY_A_PUBLIC_URL);expect(launches).toBe(2);await expect(page.getByText(/Agency policy decision: allow.*synthetic:fixture.*synthetic-validated-v1/)).toBeVisible();
});
for(const scenario of ['unknown','insufficient','stale'])test('native '+scenario+' blocks strong launch while basic service works',async({page})=>{
 await signin(page,scenario);await challenge(page);await page.getByRole('button',{name:'Cancel',exact:true}).click();await expect(page.getByText(/Verification was cancelled/)).toBeVisible();
 await page.getByRole('button',{name:'Open '+health}).click();await page.getByRole('button',{name:'Confirm launch',exact:true}).click();await expect(page).toHaveURL(url=>url.origin===process.env.CAX_AGENCY_B_PUBLIC_URL);
});
for(const scenario of ['cancel','error'])test('native provider '+scenario+' never submits protected operation',async({page})=>{
 await signin(page);await challenge(page);await page.getByLabel('Simulation scenario').selectOption(scenario);await page.getByRole('button',{name:'Sign in as Person A'}).click();
 await expect(page.getByText(scenario==='cancel'?/Verification was cancelled/:/Verification could not be completed/)).toBeVisible();
});
test('native different synthetic person cannot replace continuation account',async({page})=>{
 await signin(page);await challenge(page);await page.getByLabel('Simulation scenario').selectOption('stepup');await page.getByRole('button',{name:'Sign in as Person B'}).click();
 await expect(page.getByText(/Private actions are paused|Verification could not be completed|Verification expired/)).toBeVisible();
});
test('native sufficient initial evidence supports strong launch',async({page})=>{
 await signin(page,'sufficient');await page.getByRole('button',{name:'Open '+retirement}).click();await page.getByRole('button',{name:'Confirm launch',exact:true}).click();await expect(page).toHaveURL(url=>url.origin===process.env.CAX_AGENCY_A_PUBLIC_URL);
});
test('native agency revocation during step-up remains denied after strong proof',async({page})=>{
 await signin(page);await challenge(page);
 const inspection=JSON.parse((await operator(['--agency','agency-a','inspect','--person','person-a'])).stdout);
 await operator(['--agency','agency-a','grant','--person','person-a','--decision','revoke','--expected-version',String(inspection.grant.version),'--idempotency-key','synthetic-native-revoke-0001']);
 await page.getByLabel('Simulation scenario').selectOption('stepup');await page.getByRole('button',{name:'Sign in as Person A'}).click();
 await expect(page.getByText(/provider profile cannot currently meet/)).toBeVisible();
 await expect(page.getByRole('button',{name:'Open '+retirement})).toHaveCount(0);
 expect(JSON.parse((await operator(['--agency','agency-a','inspect','--person','person-a'])).stdout).grant.state).toBe('revoked');
});
