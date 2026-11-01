import {readFile} from 'node:fs/promises';
import {randomBytes} from 'node:crypto';
import {test,expect} from '@playwright/test';
const portal=process.env.CAX_FULLSTACK_URL ?? 'http://cax.localhost:8080';
const signInLabel=process.env.CAX_TEST_PROVIDER === 'logingov' ? 'Sign in with Login.gov sandbox' : 'Sign in with ID.me sandbox';
const reviewer=process.env.CAX_REVIEWER_URL ?? 'http://review-agency-a.localhost:8100';
test.use({trace:'off', screenshot:'off', video:'off'});
test.skip(process.env.CAX_FULLSTACK !== '1','Requires isolated local stack');
async function enterCredentials(page: import('@playwright/test').Page, id:string, password:string) {
 try {await page.getByLabel('Reviewer ID').fill(id); await page.getByLabel('Password').fill(password)} catch {throw new Error('Reviewer credential entry failed.')}
}
test('citizen and reviewer have independent origins and sessions',async ({page,context})=>{
 const credential=JSON.parse(await readFile(`${process.env.CAX_KEYS_DIR}/agency-a/reviewer.json`,'utf8'));
 await page.goto(portal); await page.getByRole('link',{name:signInLabel}).click();
 await page.getByRole('button',{name:'Sign in as Person A'}).click();
 await expect(page.getByRole('button',{name:'Sign out'})).toBeVisible();
 await page.getByRole('checkbox',{name:'Select Retirement Services Demo'}).check();
 await page.getByRole('button',{name:'Allow selected status checks'}).click();
 await page.getByRole('button',{name:'Request access to Retirement Services Demo'}).click();
 const response=page.waitForResponse(r=>r.url().includes('/api/services/retirement/requests') && r.request().method()==='POST');
 await page.getByRole('button',{name:'Confirm request access'}).click();
 const request=await (await response).json();
 const citizenCookies=await context.cookies(portal); for(const c of citizenCookies) await context.addCookies([{name:c.name,value:c.value,domain:'review-agency-a.localhost',path:'/',httpOnly:c.httpOnly,secure:false,sameSite:c.sameSite}]);
 await page.goto(reviewer); await expect(page.getByRole('button',{name:'Sign in'})).toBeVisible();
 const negative=await page.evaluate(async ()=>{
  const routes:[string,string,string?][]=[['GET','/api/reviewer/session'],['DELETE','/api/reviewer/session'],['GET','/api/reviewer/requests'],['POST','/api/reviewer/requests/unknown/decision','{"decision":"approve"}'],['POST','/api/reviewer/identities','{"id":"fake","password":"a sufficiently long password","roles":["agency-admin"]}']];
  return Promise.all(routes.map(([method,path,body])=>fetch(path,{method,body,headers:{'Content-Type':'application/json','X-Role':'agency-admin','X-Agency-ID':'agency-b','X-CSRF-Token':'forged'}}).then(r=>r.status)));
 }); expect(negative).toEqual([401,401,401,401,401]);
 const admin=JSON.parse(await readFile(`${process.env.CAX_KEYS_DIR}/agency-a/reviewer-admin.json`,'utf8'));
 const viewerPassword=randomBytes(32).toString('base64url');
 const viewerID='synthetic-viewer-'+randomBytes(12).toString('hex');
 let viewerStatuses:number[];
 try { viewerStatuses=await page.evaluate(async ({admin,viewerPassword,viewerID})=>{
  const login=await fetch('/api/reviewer/session',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(admin && {id:admin.id,password:admin.password})});const session=await login.json();
  const create=await fetch('/api/reviewer/identities',{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':session.csrf},body:JSON.stringify({id:viewerID,password:viewerPassword,roles:['viewer']})});
  await fetch('/api/reviewer/session',{method:'DELETE',headers:{'X-CSRF-Token':session.csrf}});
  const viewer=await fetch('/api/reviewer/session',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id:viewerID,password:viewerPassword})});const v=await viewer.json();
  const decision=await fetch('/api/reviewer/v2/requests/unknown/decision',{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':v.csrf,'X-Role':'agency-admin'},body:'{"decision":"approve","prompt":"","expected_version":1,"idempotency_key":"viewer-key-123456"}'});
  const configure=await fetch('/api/reviewer/identities',{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':v.csrf,'X-Role':'agency-admin'},body:'{"id":"fake","password":"a sufficiently long password","roles":["reviewer"]}'});
  await fetch('/api/reviewer/session',{method:'DELETE',headers:{'X-CSRF-Token':v.csrf}});return [login.status,create.status,viewer.status,decision.status,configure.status];
 },{admin,viewerPassword,viewerID}); } catch { throw new Error('Reviewer administration matrix failed.'); }
 expect(viewerStatuses).toEqual([200,204,200,403,403]);
 await enterCredentials(page,credential.id,credential.password);
 await page.getByRole('button',{name:'Sign in'}).click(); await expect(page.getByRole('heading',{name:'Requests'})).toBeVisible(); await expect(page.getByText(request.id)).toBeVisible();
 const otherCredential=JSON.parse(await readFile(`${process.env.CAX_KEYS_DIR}/agency-b/reviewer.json`,'utf8'));
 const otherURL=new URL(reviewer); otherURL.hostname='review-agency-b.localhost'; otherURL.port=String(Number(otherURL.port)+1);
 const other=await context.newPage(); await other.goto(otherURL.toString());
 await enterCredentials(other,otherCredential.id,otherCredential.password); await other.getByRole('button',{name:'Sign in'}).click();
 await expect(other.getByRole('heading',{name:'Requests'})).toBeVisible(); await expect(other.getByText(request.id)).toHaveCount(0); await other.close();
 const cookies=await context.cookies(); const cookie=cookies.find(c=>c.name==='reviewer_session');
 expect(cookie?.httpOnly).toBe(true); expect(cookie?.domain).toBe('review-agency-a.localhost');
 await page.getByRole('button',{name:'Sign out'}).click(); await expect(page.getByRole('button',{name:'Sign in'})).toBeVisible();
 await page.goBack(); await page.goto(reviewer); await expect(page.getByRole('button',{name:'Sign in'})).toBeVisible();
});

test('credential entry failures expose only a sanitized error',async ({page})=>{
 const marker='synthetic-secret-'+randomBytes(12).toString('hex');
 await page.setContent('<label>Reviewer ID<input></label>');page.setDefaultTimeout(200);
 let message='';try {await enterCredentials(page,'synthetic-reviewer',marker)} catch(e) {message=String(e)}
 expect(message).toContain('Reviewer credential entry failed.');expect(message).not.toContain(marker);
});
