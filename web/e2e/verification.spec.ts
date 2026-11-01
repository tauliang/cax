import {test,expect,type Page} from '@playwright/test';
// Controlled HTTP browser proofs, separate from gateway/OIDC/agency integration.
async function fixture(page:Page,outcome:'unsupported'|'cancelled'|'reconfirm'|'unknown'){
 const handle='v'.repeat(43),calls:{path:string;method:string}[]=[];
 let state='none',recovered=false;
 await page.route('http://127.0.0.1:34773/api/**',async route=>{
  const req=route.request(),path=new URL(req.url()).pathname;calls.push({path,method:req.method()});
  const expires=new Date(Date.now()+3600000).toISOString();
  const json=(value:unknown,status=200)=>route.fulfill({status,json:value,headers:{'Cache-Control':'no-store'}});
  if(path==='/api/catalog')return json({services:[{id:'retirement',name:'Retirement Services Demo',agency:'Agency A',description:'Simulated service.',simulation:true,support_url:'https://example.test/support',allowed_actions:['request_access','launch']}],bundles:[]});
  if(path==='/api/session')return json({authenticated:true,csrf_token:'fixture-csrf',expires_at:expires,verification_available:true,verification_pending:state!=='none'});
  if(path==='/api/selections')return json({revision:1,bundles:{},manual_service_ids:['retirement'],connected_service_ids:['retirement'],pending_withdrawals:[],pending_activations:[],pending_request_services:[]});
  if(path==='/api/my-services')return json({statuses:[{service_id:'retirement',state:'action_required',effect:recovered?'action_required':'assurance_required',allowed_actions:recovered?['request_access']:[],reason_code:'assurance_required',policy_version:'fixture',checked_at:new Date().toISOString(),valid_until:expires}]});
  if(path==='/api/v2/services/retirement/verification'){state='offered';return json({code:'assurance_required',verification_handle:handle},403)}
  if(path==='/api/v2/verifications/'+handle+'/begin'){
   expect(req.headers()['x-csrf-token']).toBe('fixture-csrf');
   if(outcome==='unsupported'){state='blocked';return json({code:'verification_unsupported'},403)}
   state='started';return json({url:'/verification/start?handle='+handle});
  }
  if(path==='/api/v2/verifications')return json({state,handle});
  if(path==='/api/v2/verifications/recover'){expect(req.headers()['x-csrf-token']).toBe('fixture-csrf');state='reconfirm';recovered=true;return json({state,handle})}
  if(path==='/api/v2/verifications/cancel'){state='cancelled';return route.fulfill({status:204})}
  return json({code:'unexpected'},400);
 });
 await page.route('**/verification/start?*',async route=>{
  state=outcome==='unknown'?'recovery_required':outcome;recovered=state==='reconfirm';
  await route.fulfill({status:302,headers:{Location:'/my-services?verification=return'}});
 });
 return calls;
}
for(const outcome of ['unsupported','cancelled','reconfirm','unknown'] as const){
 test('verification browser '+outcome+' requires explicit choices and never replays business work',async({page})=>{
  const calls=await fixture(page,outcome);await page.goto('/');
  await page.getByRole('button',{name:'Review verification options for Retirement Services Demo'}).click();
  await expect(page.getByRole('button',{name:'Continue verification'})).toBeVisible();
  await page.getByRole('button',{name:'Continue verification'}).click();
  if(outcome==='unsupported')await expect(page.getByText(/provider profile cannot currently meet/)).toBeVisible();
  if(outcome==='cancelled')await expect(page.getByText(/Verification was cancelled/)).toBeVisible();
  if(outcome==='reconfirm')await expect(page.getByText(/Review and confirm your transaction separately/)).toBeVisible();
  if(outcome==='unknown'){
   await expect(page.getByRole('button',{name:'Recover verification return'})).toBeVisible();
   await expect(page.getByRole('button',{name:'Request access to Retirement Services Demo'})).toHaveCount(0);
   await page.reload();await page.getByRole('button',{name:'Recover verification return'}).click();
   await expect(page.getByText(/Review and confirm your transaction separately/)).toBeVisible();
   await expect(page.getByRole('button',{name:'Request access to Retirement Services Demo'})).toBeVisible();
  }
  expect(calls.filter(c=>c.path.endsWith('/requests')||c.path.endsWith('/launch'))).toEqual([]);
  expect(await page.evaluate(()=>[localStorage.length,sessionStorage.length])).toEqual([0,0]);
 });
}
