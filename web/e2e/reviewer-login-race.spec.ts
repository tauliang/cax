import {test,expect} from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';
import {createServer,IncomingMessage,ServerResponse} from 'node:http';
import {readFile} from 'node:fs/promises';
import {resolve,extname} from 'node:path';
import {AddressInfo} from 'node:net';

function reviewerJSON(res: ServerResponse, data: unknown) {
 res.writeHead(200, {'Content-Type': 'application/json', 'X-CAX-Reviewer-Session-TTL-Ms': '900000'});
 res.end(JSON.stringify(data));
}

test('overlapping successful sign-ins cannot mismatch displayed reviewer and browser cookie', async ({page,context})=>{
 const assets=process.env.CAX_REVIEWER_TEST_ASSETS??'';if(!assets)throw new Error('private reviewer build required');
 const posts:string[]=[];let release!:()=>void,entered!:()=>void;
 const gate=new Promise<void>(r=>{release=r}), requestEntered=new Promise<void>(r=>{entered=r});
 async function handler(req:IncomingMessage,res:ServerResponse) {
  const path=new URL(req.url??'/', 'http://localhost').pathname;
  const cookie=(req.headers.cookie??'').match(/(?:^|;\s*)reviewer_session=(A|B)/)?.[1];
  const session=(id:string)=>({id,roles:['reviewer'],csrf:'csrf-'+id});
  const json=(data:unknown)=>reviewerJSON(res,data);
  if(path==='/api/reviewer/session' && req.method==='GET') {if(cookie)json(session(cookie));else res.writeHead(401).end();return}
  if(path==='/api/reviewer/session' && req.method==='POST') {
   let raw='';for await(const chunk of req)raw+=chunk;const id=JSON.parse(raw).id as string;posts.push(id);
   if(id==='A'){entered();await gate}
   res.setHeader('Set-Cookie',`reviewer_session=${id}; Path=/; HttpOnly; SameSite=Strict`);json(session(id));return;
  }
  if(path==='/api/reviewer/requests') {if(!cookie){res.writeHead(401).end();return}json({items:[{id:'request-'+cookie,account_id:'account-'+cookie,status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:['approve']}]});return}
  if(path.endsWith('/decision') && req.method==='POST') {if(req.headers['x-csrf-token']!=='csrf-'+cookie){res.writeHead(403).end();return}json({id:'request-'+cookie,state:'approved',version:2});return}
  const file=path==='/'?'index.html':path.slice(1);const full=resolve(assets,file);
  if(!full.startsWith(resolve(assets)+'/')){res.writeHead(404).end();return}
  try {const data=await readFile(full);const ext=extname(full);res.writeHead(200,{'Content-Type':ext==='.js'?'text/javascript':ext==='.css'?'text/css':'text/html'});res.end(data)}catch{res.writeHead(404).end()}
 }
 const server=createServer((req,res)=>{void handler(req,res).catch(()=>res.writeHead(500).end())});
 await new Promise<void>(r=>server.listen(0,'127.0.0.1',r));const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 try {
  await page.goto(base);await page.getByLabel('Reviewer ID').fill('A');await page.getByLabel('Password').fill('secret');await page.getByRole('button',{name:'Sign in'}).click();await requestEntered;
  await page.getByLabel('Reviewer ID').fill('B');await page.getByLabel('Password').fill('secret');
  await page.locator('form').evaluate(form=>form.dispatchEvent(new Event('submit',{bubbles:true,cancelable:true})));
  // Allow an erroneously dispatched second HTTP request to complete before A's real response headers.
  await new Promise<void>(r=>{const timer=setInterval(()=>{if(posts.includes('B')){clearInterval(timer);clearTimeout(timeout);r()}},10);const timeout=setTimeout(()=>{clearInterval(timer);r()},500)});
  if(posts.includes('B'))await expect(page.getByText('Signed in as B')).toBeVisible();
  release();await expect.poll(async()=>((await context.cookies(base)).find(c=>c.name==='reviewer_session')?.value)).toBe('A');
  await expect(page.getByRole('heading',{name:'Requests'})).toBeVisible();
  await page.getByLabel('Status').selectOption('pending');await expect(page.getByText('request-A')).toBeVisible();
  expect(posts).toEqual(['A']);await expect(page.getByText('Signed in as A')).toBeVisible();
  await page.getByRole('button',{name:'approve'}).click();await expect(page.getByText(/Decision recorded/)).toBeVisible();
 } finally {release();await new Promise<void>((r,reject)=>server.close(e=>e?reject(e):r()))}
});

async function isolatedFixture(assets:string,mode:'history'|'retry', actions: string[] = []) {
 let release!:()=>void,arrived!:()=>void;const gate=new Promise<void>(r=>{release=r}), entered=new Promise<void>(r=>{arrived=r});const posts:string[]=[];let sessionReads=0;
 const server=createServer(async(req,res)=>{
  try {
   const path=new URL(req.url??'/', 'http://localhost').pathname;
   const cookie=(req.headers.cookie??'').match(/(?:^|;\s*)reviewer_session=(A|B)/)?.[1];
   const session=(id:string)=>({id,roles:['reviewer'],csrf:'csrf-'+id});
   const json=(data:unknown)=>reviewerJSON(res,data);
   if(path==='/api/reviewer/session' && req.method==='GET'){sessionReads++;if(cookie)json(session(cookie));else res.writeHead(401).end();return}
   if(path==='/api/reviewer/session' && req.method==='POST'){
    let raw='';for await(const chunk of req)raw+=chunk;const id=JSON.parse(raw).id as string;posts.push(id);
    if(posts.length===1){arrived();await gate;if(mode==='retry'){res.writeHead(401).end();return}}
    res.setHeader('Set-Cookie',`reviewer_session=${id}; Path=/; HttpOnly; SameSite=Strict`);json(session(id));return;
   }
   if(path==='/api/reviewer/requests'){if(!cookie){res.writeHead(401).end();return}json({items:[{id:'request-'+cookie,account_id:'account-'+cookie,status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions}]});return}
   const full=resolve(assets,path==='/'?'index.html':path.slice(1));if(!full.startsWith(resolve(assets)+'/')){res.writeHead(404).end();return}
   const data=await readFile(full);const ext=extname(full);res.writeHead(200,{'Content-Type':ext==='.js'?'text/javascript':ext==='.css'?'text/css':'text/html'});res.end(data);
  } catch {if(!res.headersSent)res.writeHead(500);res.end()}
 });
 await new Promise<void>(r=>server.listen(0,'127.0.0.1',r));return {base:`http://127.0.0.1:${(server.address() as AddressInfo).port}`,posts,entered,release,reads:()=>sessionReads,close:()=>new Promise<void>((r,reject)=>server.close(e=>e?reject(e):r()))};
}

test('history restoration during login cannot install a conflicting cookie-bound identity',async({page,context})=>{
 const assets=process.env.CAX_REVIEWER_TEST_ASSETS??'';if(!assets)throw new Error('private reviewer build required');const f=await isolatedFixture(assets,'history');
 try {
  const restore=page.waitForResponse(r=>r.url().endsWith('/api/reviewer/session') && r.request().method()==='GET');await page.goto(f.base);await restore;
  await context.addCookies([{name:'reviewer_session',value:'A',url:f.base,httpOnly:true,sameSite:'Strict'}]);
  await page.getByLabel('Reviewer ID').fill('B');await page.getByLabel('Password').fill('secret');await page.getByRole('button',{name:'Sign in'}).click();await f.entered;
  await page.evaluate(()=>window.dispatchEvent(new PageTransitionEvent('pageshow',{persisted:true})));
  await new Promise<void>(r=>{const timer=setInterval(()=>{if(f.reads()>1){clearInterval(timer);clearTimeout(timeout);r()}},10);const timeout=setTimeout(()=>{clearInterval(timer);r()},500)});
  if(f.reads()>1)await expect(page.getByText('Signed in as A')).toBeVisible();
  f.release();await expect.poll(async()=>((await context.cookies(f.base)).find(c=>c.name==='reviewer_session')?.value)).toBe('B');
  await expect(page.getByText(/Signed in as/)).toHaveCount(0);expect(f.reads()).toBe(1);await expect(page.getByRole('button',{name:'Sign in'})).toBeEnabled();
  await page.getByLabel('Reviewer ID').fill('B');await page.getByLabel('Password').fill('secret');await page.getByRole('button',{name:'Sign in'}).click();
  await expect(page.getByText('Signed in as B')).toBeVisible();await expect(page.getByText('request-B')).toBeVisible();expect(f.posts).toEqual(['B','B']);
 }finally{f.release();await f.close()}
});

test('a failed real HTTP sign-in releases the guard for deliberate retry',async({page,context})=>{
 const assets=process.env.CAX_REVIEWER_TEST_ASSETS??'';if(!assets)throw new Error('private reviewer build required');const f=await isolatedFixture(assets,'retry');
 try {
  await page.goto(f.base);await page.getByLabel('Reviewer ID').fill('A');await page.getByLabel('Password').fill('secret');await page.getByRole('button',{name:'Sign in'}).click();await f.entered;
  await expect(page.getByRole('button',{name:'Sign in'})).toBeDisabled();await page.locator('form').evaluate(form=>form.dispatchEvent(new Event('submit',{bubbles:true,cancelable:true})));expect(f.posts).toEqual(['A']);
  f.release();await expect(page.getByRole('alert')).toContainText('Sign in failed');await expect(page.getByLabel('Password')).toHaveValue('');await expect(page.getByRole('button',{name:'Sign in'})).toBeEnabled();
  await page.getByLabel('Password').fill('secret');await page.getByRole('button',{name:'Sign in'}).click();await expect(page.getByText('Signed in as A')).toBeVisible();await expect(page.getByText('request-A')).toBeVisible();
  expect((await context.cookies(f.base)).find(c=>c.name==='reviewer_session')?.value).toBe('A');expect(f.posts).toEqual(['A','A']);
 }finally{f.release();await f.close()}
});


test('reviewer requests and permitted decisions reflow and work by keyboard', async ({ page, context }) => {
  const assets = process.env.CAX_REVIEWER_TEST_ASSETS;
  if (!assets) throw new Error('private reviewer build required');
  const fixture = await isolatedFixture(assets, 'history', ['approve']);
  try {
    await page.setViewportSize({ width: 320, height: 780 });
    await context.addCookies([{ name: 'reviewer_session', value: 'A', url: fixture.base, httpOnly: true }]);
    await page.goto(fixture.base);
    const queue = page.getByRole('region', { name: 'Requests', exact: true });
    const card = queue.getByRole('article', { name: 'Request request-A' });
    await expect(card.getByRole('heading', { name: 'request-A' })).toBeVisible();
    await expect(card.getByText('Pending', { exact: true })).toBeVisible();
    await card.getByRole('button', { name: 'View information for request-A' }).focus();
    await page.keyboard.press('Tab');
    await expect(card.getByRole('button', { name: 'Approve', exact: true })).toBeFocused();
    await expect(card.getByRole('button', { name: 'Deny', exact: true })).toHaveCount(0);
    const grants = page.getByRole('region', { name: 'Grants and access reviews' });
    expect((await queue.boundingBox())!.y).toBeLessThan((await grants.boundingBox())!.y);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
    const results = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa']).analyze();
    expect(results.violations.filter(violation => violation.impact === 'critical' || violation.impact === 'serious')).toEqual([]);
  } finally {
    await fixture.close();
  }
});
