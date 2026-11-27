import {test,expect,Page,BrowserContext} from '@playwright/test';
import {readFile} from 'node:fs/promises';
import {randomBytes} from 'node:crypto';
import {createServer,request as httpRequest,IncomingMessage,ServerResponse} from 'node:http';
import {AddressInfo} from 'node:net';

const reviewer=process.env.CAX_REVIEWER_URL ?? 'http://review-agency-a.localhost:18100';
test.use({trace:'off',screenshot:'off',video:'off'});
test.skip(process.env.CAX_FULLSTACK!=='1','Requires an independently owned native fixture');

type Credentials={id:string;password:string};
async function identities(context:BrowserContext):Promise<[Credentials,Credentials]> {
 const keys=process.env.CAX_KEYS_DIR;if(!keys)throw new Error('owned fixture keys required');
 const first=JSON.parse(await readFile(`${keys}/agency-a/reviewer-admin.json`,'utf8')) as Credentials;
 const admin=JSON.parse(await readFile(`${keys}/agency-a/reviewer-admin.json`,'utf8')) as Credentials;
 const second={id:'synthetic-other-'+randomBytes(12).toString('hex'),password:randomBytes(32).toString('base64url')};
 const page=await context.newPage();try {await page.goto(reviewer);
  const result=await page.evaluate(async({admin,second})=>{
   const login=await fetch('/api/reviewer/session',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id:admin.id,password:admin.password})});if(!login.ok)return [login.status,0,0];
   const session=await login.json();const created=await fetch('/api/reviewer/identities',{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':session.csrf},body:JSON.stringify({...second,roles:['agency-admin']})});
   const out=await fetch('/api/reviewer/session',{method:'DELETE',headers:{'X-CSRF-Token':session.csrf}});return [login.status,created.status,out.status];
  },{admin,second});console.log('REVIEWER_PROXY '+JSON.stringify({stage:'identity-setup',statuses:result}));expect(result).toEqual([200,204,204]);
 } finally {await page.close()}
 return [first,second];
}
async function submit(page:Page,c:Credentials):Promise<string>{
 await page.getByLabel('Reviewer ID').fill(c.id);await page.getByLabel('Password').fill(c.password);
 const response=page.waitForResponse(r=>r.url().endsWith('/api/reviewer/session')&&r.request().method()==='POST');await page.getByRole('button',{name:'Sign in'}).click();const r=await response;expect(r.status()).toBe(200);const s=await r.json();await expect(page.getByText('Signed in as '+c.id)).toBeVisible();return s.csrf as string;
}
async function staleChecks(stale:Page,live:Page,token:string,liveID:string){
 const results=await stale.evaluate(async token=>{
  const headers={'X-CSRF-Token':token};const routes:[string,string][]=[['GET','/api/reviewer/requests'],['GET','/api/reviewer/v2/requests/not-a-real-request'],['GET','/api/reviewer/v2/grants'],['POST','/api/reviewer/v2/requests/not-a-real-request/decision'],['POST','/api/reviewer/v2/grants/not-a-real-account/decision'],['POST','/api/reviewer/identities'],['DELETE','/api/reviewer/session']];
  return Promise.all(routes.map(async([method,path])=>{const r=await fetch(path,{method,headers});return {status:r.status,cookie:r.headers.get('set-cookie')}}));
 },token);expect(results.map(x=>x.status)).toEqual([401,401,401,401,401,401,401]);
 const liveSession=await live.evaluate(async()=>{const r=await fetch('/api/reviewer/session');return {status:r.status,body:await r.json()}});expect(liveSession.status).toBe(200);expect(liveSession.body.id).toBe(liveID);
 const liveReads=await live.evaluate(async()=>{const s=await(await fetch('/api/reviewer/session')).json();return Promise.all(['/api/reviewer/requests','/api/reviewer/v2/grants'].map(async p=>(await fetch(p,{headers:{'X-CSRF-Token':s.csrf}})).status))});expect(liveReads).toEqual([200,200]);
 const created=await live.evaluate(async()=>{const s=await(await fetch('/api/reviewer/session')).json();const id='current-'+crypto.randomUUID();const r=await fetch('/api/reviewer/identities',{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':s.csrf},body:JSON.stringify({id,password:'synthetic-long-password-'+crypto.randomUUID(),roles:['viewer']})});return r.status});expect(created).toBe(204);
 await stale.getByLabel('Status').selectOption('pending');await expect(stale.getByRole('button',{name:'Sign in'})).toBeVisible();await expect(stale.getByText(/Signed in as/)).toHaveCount(0);
 await live.getByRole('button',{name:'Load grants and reviews'}).click();await expect(live.getByText('Signed in as '+liveID)).toBeVisible();
}

test('sequential cross-tab identity changes fail closed without signing out the active reviewer',async({context})=>{
 await proxyFaultChecks();await proxyOriginChecks();const [a,b]=await identities(context);const first=await context.newPage(),second=await context.newPage();try{
  await first.goto(reviewer);await second.goto(reviewer);const token=await submit(first,a);await submit(second,b);await staleChecks(first,second,token,b.id);
  await second.getByRole('button',{name:'Sign out'}).click();await expect(second.getByRole('button',{name:'Sign in'})).toBeVisible();
  expect(await second.evaluate(async()=> (await fetch('/api/reviewer/session')).status)).toBe(401);
 }finally{await first.close();await second.close()}
});

function bounded<T>(work:Promise<T>,ms:number,label:string):Promise<T>{
 return new Promise((resolve,reject)=>{const timer=setTimeout(()=>reject(new Error(label)),ms);work.then(value=>{clearTimeout(timer);resolve(value)},error=>{clearTimeout(timer);reject(error)});});
}

async function delayedProxy(holdID:string,targetOrigin=reviewer,deadlineMs=10000){
 const target=new URL(targetOrigin);if(target.protocol!=='http:'||target.hostname!=='review-agency-a.localhost'||!target.port||target.origin!==targetOrigin)throw new Error('Owned reviewer origin required');
 const started=Date.now();let entered!:()=>void,fail!:(error:Error)=>void,release!:()=>void,base='';
 const held=new Promise<void>((resolve,reject)=>{entered=resolve;fail=reject}),gate=new Promise<void>(r=>{release=r});held.catch(()=>{});
 const trace=(stage:string,role:string,status?:number)=>console.log('REVIEWER_PROXY '+JSON.stringify({stage,role,...(status===undefined?{}:{status}),elapsed_ms:Date.now()-started}));
 const server=createServer(async(req:IncomingMessage,res:ServerResponse)=>{
  let isHeld=false;
  try{
   const chunks:Buffer[]=[];for await(const x of req)chunks.push(Buffer.from(x));const body=Buffer.concat(chunks);
   const login=req.url==='/api/reviewer/session'&&req.method==='POST';if(login)isHeld=JSON.parse(body.toString()).id===holdID;
   const headers={...req.headers,host:target.host};if(req.headers.origin===base)headers.origin=target.origin;
   let upstreamResponse:IncomingMessage|undefined;
   const up=httpRequest({host:'127.0.0.1',port:Number(target.port),path:req.url,method:req.method,headers},async response=>{
    upstreamResponse=response;const code=response.statusCode??502;
    if(login){trace('login-response',isHeld?'held':'other',code);if(isHeld&&code!==200)fail(new Error(`Held login failed with status ${code}`));}
    response.on('aborted',()=>{if(isHeld)fail(new Error('Held login response aborted'));res.destroy()});
    response.on('error',()=>{if(isHeld)fail(new Error('Held login response failed'));res.destroy()});
    if(isHeld&&code===200){entered();await gate}
    if(res.destroyed){response.destroy();return}res.writeHead(code,response.headers);response.pipe(res);
   });
   // A wall-clock deadline covers headers, an intentional hold, and the whole
   // response body; periodic upstream bytes cannot extend it.
   const deadline=setTimeout(()=>{if(login)trace('response-deadline',isHeld?'held':'other');if(isHeld)fail(new Error('Held login response deadline exceeded'));upstreamResponse?.destroy();up.destroy();if(!res.destroyed){if(!res.headersSent){res.writeHead(502);res.end()}else res.destroy()}},deadlineMs);
   const clearDeadline=()=>clearTimeout(deadline);
   up.on('error',()=>{clearDeadline();if(login)trace('upstream-error',isHeld?'held':'other');if(isHeld)fail(new Error('Held login upstream failed'));if(!res.destroyed){if(!res.headersSent){res.writeHead(502);res.end()}else res.destroy()}});
   res.on('finish',clearDeadline);
   res.on('close',()=>{clearDeadline();if(!res.writableFinished){if(isHeld)fail(new Error('Held login client disconnected'));upstreamResponse?.destroy();up.destroy()}});
   up.end(body);
  }catch{if(req.method==='POST'&&req.url==='/api/reviewer/session')fail(new Error('Held login proxy request failed'));if(!res.headersSent)res.writeHead(500);res.end()}
 });
 await new Promise<void>((resolve,reject)=>{server.once('error',reject);server.listen(0,'127.0.0.1',()=>{server.off('error',reject);resolve()})});
 base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 const close=async()=>{release();const finished=new Promise<void>((resolve,reject)=>server.close(e=>e?reject(e):resolve()));server.closeAllConnections();await bounded(finished,5000,'Reviewer proxy shutdown timed out')};
 const waiting=bounded(held,10000,'Held login response timed out');waiting.catch(()=>{});
 return {base,held:waiting,release,close};
}

// Exercise failed held responses against a disposable localhost server without
// consuming an agency login attempt or touching real fixture credentials.
async function proxyFaultChecks(){
 for(const mode of ['status','network','abort','body'] as const){
  let reached!:()=>void;const arrived=new Promise<void>(r=>{reached=r});
  const fake=createServer((req,res)=>{req.resume();reached();if(mode==='status'){res.writeHead(429,{'Connection':'close'});res.end()}else if(mode==='network')req.socket.destroy();else if(mode==='body'){res.writeHead(200,{'Content-Type':'application/json','Connection':'close'});res.write('{\"partial\":');const drip=setInterval(()=>res.write(' '),40);res.on('close',()=>clearInterval(drip))}});
  await new Promise<void>((resolve,reject)=>{fake.once('error',reject);fake.listen(0,'127.0.0.1',()=>{fake.off('error',reject);resolve()})});
  let proxy:Awaited<ReturnType<typeof delayedProxy>>|undefined;
  try{
   const current=await delayedProxy('synthetic-held',`http://review-agency-a.localhost:${(fake.address() as AddressInfo).port}`,mode==='body'?300:10000);proxy=current;
   const rejected=current.held.then(()=>false,()=>true);
   if(mode==='body'){
    let status=0,partial=false;const completed=new Promise<boolean>(resolve=>{const req=httpRequest(current.base+'/api/reviewer/session',{method:'POST',agent:false,headers:{'Content-Type':'application/json','Connection':'close'}},r=>{status=r.statusCode??0;r.on('data',()=>{partial=true});r.on('end',()=>resolve(false));r.on('aborted',()=>resolve(true));r.on('error',()=>resolve(true))});req.on('error',()=>resolve(true));req.end(JSON.stringify({id:'synthetic-held'}))});
    await current.held;current.release();expect(await bounded(completed,2000,'Synthetic partial body did not terminate')).toBe(true);expect(status).toBe(200);expect(partial).toBe(true);
    console.log('REVIEWER_PROXY '+JSON.stringify({stage:'fault-check',role:'held',kind:mode,status,deadline_ms:300}));
   }else if(mode==='abort'){
    const req=httpRequest(current.base+'/api/reviewer/session',{method:'POST',agent:false,headers:{'Content-Type':'application/json','Connection':'close'}});req.on('error',()=>{});req.end(JSON.stringify({id:'synthetic-held'}));
    await bounded(arrived,10000,'Synthetic upstream arrival timed out');req.destroy();expect(await rejected).toBe(true);
    console.log('REVIEWER_PROXY '+JSON.stringify({stage:'fault-check',role:'held',kind:mode}));
   }else{
    const status=await bounded(new Promise<number>((resolve,reject)=>{const req=httpRequest(current.base+'/api/reviewer/session',{method:'POST',agent:false,headers:{'Content-Type':'application/json','Connection':'close'}},r=>{r.resume();r.on('end',()=>resolve(r.statusCode??0))});req.on('error',reject);req.end(JSON.stringify({id:'synthetic-held'}))}),10000,'Synthetic proxy fault request timed out');
    expect(status).toBe(mode==='status'?429:502);expect(await rejected).toBe(true);
    console.log('REVIEWER_PROXY '+JSON.stringify({stage:'fault-check',role:'held',kind:mode,status}));
   }
  }finally{
   const stopFake=async()=>{const finished=new Promise<void>((resolve,reject)=>fake.close(e=>e?reject(e):resolve()));fake.closeAllConnections();await bounded(finished,5000,'Synthetic upstream shutdown timed out')};
   const cleanup=await Promise.allSettled([...(proxy?[proxy.close()]:[]),stopFake()]);for(const result of cleanup)if(result.status==='rejected')throw result.reason;
  }
 }
}
// Only the proxy's own browser origin may be translated to the reviewer origin.
async function proxyOriginChecks(){
 const origins:string[]=[];const fake=createServer((req,res)=>{origins.push(req.headers.origin??'');req.resume();res.writeHead(200,{'Connection':'close'});res.end()});
 await new Promise<void>((resolve,reject)=>{fake.once('error',reject);fake.listen(0,'127.0.0.1',()=>{fake.off('error',reject);resolve()})});
 let proxy:Awaited<ReturnType<typeof delayedProxy>>|undefined;
 try{
  const target=`http://review-agency-a.localhost:${(fake.address() as AddressInfo).port}`,current=await delayedProxy('synthetic-held',target);proxy=current;
  const send=(origin:string)=>bounded(new Promise<number>((resolve,reject)=>{const req=httpRequest(current.base+'/api/reviewer/session',{method:'POST',agent:false,headers:{'Content-Type':'application/json','Connection':'close',Origin:origin}},r=>{r.resume();r.on('end',()=>resolve(r.statusCode??0))});req.on('error',reject);req.end(JSON.stringify({id:'synthetic-held'}))}),10000,'Synthetic origin check timed out');
  const first=send(current.base);await current.held;current.release();expect(await first).toBe(200);const unrelated='http://127.0.0.1:1';expect(await send(unrelated)).toBe(200);expect(origins).toEqual([target,unrelated]);
  console.log('REVIEWER_PROXY '+JSON.stringify({stage:'origin-check',role:'synthetic',matched:true}));
 }finally{
  const stopFake=async()=>{const finished=new Promise<void>((resolve,reject)=>fake.close(e=>e?reject(e):resolve()));fake.closeAllConnections();await bounded(finished,5000,'Synthetic origin server shutdown timed out')};
  const cleanup=await Promise.allSettled([...(proxy?[proxy.close()]:[]),stopFake()]);for(const result of cleanup)if(result.status==='rejected')throw result.reason;
 }
}
for(const hold of ['first','second'] as const){
 test(`out-of-order real agency login responses preserve cross-tab identity when ${hold} response is late`,async({context})=>{
  const started=Date.now(),mark=(stage:string)=>console.log('REVIEWER_PROXY '+JSON.stringify({case:hold,stage,elapsed_ms:Date.now()-started}));mark('case-start');
  const [a,b]=await identities(context);mark('identity-ready');const delayed=hold==='first'?a:b,other=hold==='first'?b:a;const proxy=await delayedProxy(delayed.id);const late=await context.newPage(),early=await context.newPage();
  try{
   await late.goto(proxy.base);await early.goto(proxy.base);mark('pages-ready');
   await late.getByLabel('Reviewer ID').fill(delayed.id);await late.getByLabel('Password').fill(delayed.password);await late.getByRole('button',{name:'Sign in'}).click();mark('held-wait');await proxy.held;mark('held-ready');
   const oldToken=await submit(early,other);mark('other-signed-in');proxy.release();await expect(late.getByText('Signed in as '+delayed.id)).toBeVisible();mark('late-signed-in');await staleChecks(early,late,oldToken,delayed.id);mark('stale-checks-passed');
  }finally{
   mark('cleanup-start');proxy.release();const pages=await Promise.allSettled([bounded(late.close(),5000,'Late page shutdown timed out'),bounded(early.close(),5000,'Early page shutdown timed out')]);const proxyResult=await Promise.allSettled([proxy.close()]);for(const result of [...pages,...proxyResult])if(result.status==='rejected')throw result.reason;mark('cleanup-complete');
  }
 });
}
