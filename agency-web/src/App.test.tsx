import "@testing-library/jest-dom/vitest";
import { afterEach } from "vitest";
import { cleanup } from "@testing-library/react";
afterEach(() => { cleanup(); sessionStorage.clear(); });

import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { expect, test, vi } from 'vitest';
import App from './App';

test('reviewer signs in, sees a scoped queue and logs out', async () => {
 const fetcher = vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
  if (String(url).endsWith('/session') && !init) return new Response('', {status:401});
  if (String(url).endsWith('/session') && init?.method === 'POST') return Response.json({id:'reviewer', roles:['reviewer'], csrf:'token'});
  if (String(url).includes('/requests')) return Response.json({items:[{id:'req-1',account_id:'acct-1',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:86400,actions:['approve','deny']}]});
  return new Response(null,{status:204});
 }); vi.stubGlobal('fetch',fetcher);
 render(<App />);
 fireEvent.change(await screen.findByLabelText('Reviewer ID'), {target:{value:'reviewer'}});
 fireEvent.change(screen.getByLabelText('Password'), {target:{value:'secret'}});
 fireEvent.click(screen.getByRole('button',{name:'Sign in'}));
 expect(await screen.findByText('req-1')).toBeTruthy();
 fireEvent.click(screen.getByRole('button',{name:'Sign out'}));
 await waitFor(()=>expect(screen.getByRole('button',{name:'Sign in'})).toBeTruthy());
});

test('restores a session, filters, pages and decides', async () => {
 let requests=0;
 const fetcher=vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(String(url).endsWith('/session')) return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  if(init?.method==='POST') return new Response(null,{status:204});
  requests++;
  return Response.json({items:[{id:'req-2',account_id:'acct-2',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:86400,actions:['approve']}],next_cursor:requests===1?'req-2':undefined});
 }); vi.stubGlobal('fetch',fetcher); render(<App />);
 expect(await screen.findByText('req-2')).toBeTruthy();
 fireEvent.click(screen.getByRole('button',{name:'Next page'}));
 await waitFor(()=>expect(fetcher).toHaveBeenCalledWith(expect.stringContaining('cursor=req-2')));
 fireEvent.change(screen.getByLabelText('Status'),{target:{value:'pending'}});
 await waitFor(()=>expect(fetcher).toHaveBeenCalledWith(expect.stringContaining('status=pending')));
 fireEvent.click(screen.getByRole('button',{name:'approve'}));
 await waitFor(()=>expect(fetcher).toHaveBeenCalledWith('/api/reviewer/v2/requests/req-2/decision',expect.objectContaining({method:'POST'})));
});

test('reports sign-in and queue failures', async () => {
 const fetcher=vi.fn(async (_url:RequestInfo|URL,init?:RequestInit)=>new Response('',{status:init?.method==='POST'?401:503})); vi.stubGlobal('fetch',fetcher); render(<App />);
 fireEvent.change(await screen.findByLabelText('Reviewer ID'),{target:{value:'reviewer'}});fireEvent.change(screen.getByLabelText('Password'),{target:{value:'wrong'}});fireEvent.click(screen.getByRole('button',{name:'Sign in'}));
 expect(await screen.findByRole('alert')).toHaveTextContent('Sign in failed.');
});

test('reports a failed queue and a failed decision', async () => {
 let count=0;
 vi.stubGlobal('fetch',vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(String(url).endsWith('/session')) return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  if(init?.method==='POST') return new Response('',{status:403});
  if(++count===1) return new Response('',{status:503});
  return Response.json({items:[{id:'req-3',account_id:'acct-3',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:86400,actions:['deny']}]});
 })); render(<App />);
 expect(await screen.findByRole('alert')).toHaveTextContent('Unable to load requests.');
 fireEvent.change(screen.getByLabelText('Status'),{target:{value:'pending'}});
 fireEvent.click(await screen.findByRole('button',{name:'deny'}));
 await waitFor(()=>expect(screen.getByRole('alert')).toHaveTextContent('Decision failed.'));
});

test('reports a network failure when restoring a session', async () => {
 vi.stubGlobal('fetch',vi.fn().mockRejectedValue(new Error('offline'))); render(<App />);
 expect(await screen.findByRole('alert')).toHaveTextContent('Unable to connect.');
});

test('failed logout hides private data, blocks actions, ignores late results and retries revocation', async () => {
 let finishQueue!: (r:Response)=>void; let logoutCount=0;
 const queue=new Promise<Response>(resolve=>{finishQueue=resolve});
 const fetcher=vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(String(url).endsWith('/session') && !init) return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  if(init?.method==='DELETE') return ++logoutCount===1 ? new Response('',{status:503}) : new Response(null,{status:204});
  if(String(url).includes('/requests')) return queue;
  return new Response(null,{status:204});
 });vi.stubGlobal('fetch',fetcher);render(<App />);
 fireEvent.click(await screen.findByRole('button',{name:'Sign out'}));
 expect(await screen.findByRole('alert')).toHaveTextContent('Sign out failed');
 expect(screen.queryByRole('button',{name:'Sign in'})).toBeNull();
 expect(screen.queryByRole('heading',{name:'Requests'})).toBeNull();
 finishQueue(Response.json({items:[{id:'late-secret',account_id:'acct',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:['approve']}]}));
 await waitFor(()=>expect(screen.queryByText('late-secret')).toBeNull());
 expect(screen.queryByRole('button',{name:'approve'})).toBeNull();
 fireEvent.click(screen.getByRole('button',{name:'Retry sign out'}));
 expect(await screen.findByRole('button',{name:'Sign in'})).toBeTruthy();
 expect(fetcher.mock.calls.filter(([,init])=>init?.method==='DELETE')).toHaveLength(2);
});

test('a rejected logout remains retryable after a network failure', async () => {
 let calls=0;
 vi.stubGlobal('fetch',vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(String(url).endsWith('/session') && !init)return Response.json({id:'reviewer',roles:['viewer'],csrf:'token'});
  if(init?.method==='DELETE'){calls++;if(calls===1)return new Response('',{status:403});if(calls===2)throw new Error('offline');return new Response(null,{status:204})}
  return Response.json({items:[]});
 }));render(<App />);
 fireEvent.click(await screen.findByRole('button',{name:'Sign out'}));expect(await screen.findByRole('alert')).toHaveTextContent('Sign out failed');
 fireEvent.click(screen.getByRole('button',{name:'Retry sign out'}));await waitFor(()=>expect(calls).toBe(2));expect(screen.getByRole('alert')).toHaveTextContent('Sign out failed');
 fireEvent.click(await screen.findByRole('button',{name:'Retry sign out'}));expect(await screen.findByRole('button',{name:'Sign in'})).toBeTruthy();
});

test('a decision response arriving after logout cannot reload private data', async () => {
 let finish!: (r:Response)=>void;const pending=new Promise<Response>(resolve=>{finish=resolve});let queues=0;
 vi.stubGlobal('fetch',vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(String(url).endsWith('/session') && !init)return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  if(init?.method==='DELETE')return new Response(null,{status:204});
  if(init?.method==='POST')return pending;
  queues++;return Response.json({items:[{id:'req-late',account_id:'acct',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:['approve']}]});
 }));render(<App />);fireEvent.click(await screen.findByRole('button',{name:'approve'}));fireEvent.click(screen.getByRole('button',{name:'Sign out'}));
 expect(await screen.findByRole('button',{name:'Sign in'})).toBeTruthy();finish(new Response(null,{status:204}));
 await waitFor(()=>expect(screen.queryByText('req-late')).toBeNull());expect(queues).toBe(1);
});

test('reload after failed logout preserves the revocation retry and does not restore the session', async () => {
 let deletes=0,restores=0;
 const fetcher=vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(String(url).endsWith('/session') && !init){restores++;return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'})}
  if(init?.method==='DELETE')return ++deletes===1?new Response('',{status:503}):new Response(null,{status:204});
  return Response.json({items:[]});
 });vi.stubGlobal('fetch',fetcher);const first=render(<App />);fireEvent.click(await screen.findByRole('button',{name:'Sign out'}));
 expect(await screen.findByRole('alert')).toHaveTextContent('Sign out failed');first.unmount();render(<App />);
 expect(await screen.findByRole('button',{name:'Retry sign out'})).toBeTruthy();expect(screen.queryByRole('heading',{name:'Requests'})).toBeNull();expect(restores).toBe(1);
 fireEvent.click(screen.getByRole('button',{name:'Retry sign out'}));expect(await screen.findByRole('button',{name:'Sign in'})).toBeTruthy();
});

test('a retry accepts an already absent session after a lost logout response', async () => {
 let deletes=0;vi.stubGlobal('fetch',vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(init?.method==='DELETE'){if(++deletes===1)throw new Error('response lost');return new Response('',{status:401})}
  if(String(url).endsWith('/session') && !init)return Response.json({id:'reviewer',roles:['viewer'],csrf:'token'});
  return Response.json({items:[]});
 }));render(<App />);fireEvent.click(await screen.findByRole('button',{name:'Sign out'}));expect(await screen.findByRole('alert')).toHaveTextContent('Sign out failed');
 fireEvent.click(screen.getByRole('button',{name:'Retry sign out'}));expect(await screen.findByRole('button',{name:'Sign in'})).toBeTruthy();
});

test('requests structured information with request version and retry key', async () => {
 const fetcher=vi.fn(async (url:RequestInfo | URL, init?:RequestInit) => {
  if(String(url)==='/api/reviewer/session') return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  if(String(url).includes('/decision')) return Response.json({id:'req-3',state:'information_required',version:2,prompt_version:1});
  return Response.json({items:[{id:'req-3',account_id:'acct-3',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:['request_information']}]});
 });
 vi.stubGlobal('fetch',fetcher); render(<App/>);
 fireEvent.click(await screen.findByRole('button',{name:'Request information'}));
 await waitFor(()=>expect(fetcher).toHaveBeenCalledWith('/api/reviewer/v2/requests/req-3/decision',expect.objectContaining({method:'POST',body:expect.stringContaining('"expected_version":1')})));
});

test('reviewer opens current structured answer and versions', async () => {
 vi.stubGlobal('fetch',vi.fn(async (url:RequestInfo|URL)=>{
  if(String(url)==='/api/reviewer/session') return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  if(String(url)==='/api/reviewer/v2/requests/req-detail') return Response.json({id:'req-detail',state:'pending',version:3,prompt_version:1,prompt:'confirm_synthetic_eligibility',response:'yes'});
  return Response.json({items:[{id:'req-detail',account_id:'acct',status:'pending',version:3,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:['approve']}]});
 })); render(<App/>); fireEvent.click(await screen.findByRole('button',{name:'View information for req-detail'}));
 expect(await screen.findByText('Answer: Yes')).toBeVisible(); expect(screen.getByText('Prompt version: 1')).toBeVisible(); expect(screen.getByText('Request version: 3')).toBeVisible();
});

test('detail arriving after logout cannot restore a private answer', async () => {
 let finish!: (r:Response)=>void; const pending=new Promise<Response>(resolve=>{finish=resolve});
 vi.stubGlobal('fetch',vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(init?.method==='DELETE') return new Response(null,{status:204});
  if(String(url)==='/api/reviewer/session') return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  if(String(url)==='/api/reviewer/v2/requests/req-detail') return pending;
  return Response.json({items:[{id:'req-detail',account_id:'acct',status:'pending',version:3,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:['approve']}]});
 })); render(<App/>); fireEvent.click(await screen.findByRole('button',{name:'View information for req-detail'})); fireEvent.click(screen.getByRole('button',{name:'Sign out'}));
 expect(await screen.findByRole('button',{name:'Sign in'})).toBeTruthy(); finish(Response.json({id:'req-detail',state:'pending',version:3,prompt_version:1,prompt:'confirm_synthetic_eligibility',response:'yes'}));
 await waitFor(()=>expect(screen.queryByText('Answer: Yes')).toBeNull());
});

test('reviewer sees a no answer or an unanswered prompt without exposing detail to viewers', async () => {
 let role='reviewer'; let answer='no';
 const fetcher=vi.fn(async (url:RequestInfo|URL)=>{
  if(String(url)==='/api/reviewer/session')return Response.json({id:'staff',roles:[role],csrf:'token'});
  if(String(url).startsWith('/api/reviewer/v2/requests/'))return Response.json({id:'req-detail',state:'pending',version:3,prompt_version:1,prompt:'confirm_synthetic_eligibility',response:answer});
  return Response.json({items:[{id:'req-detail',account_id:'acct',status:'pending',version:3,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:[]}]});
 }); vi.stubGlobal('fetch',fetcher);const view=render(<App/>); fireEvent.click(await screen.findByRole('button',{name:'View information for req-detail'})); expect(await screen.findByText('Answer: No')).toBeVisible();
 answer='';fireEvent.click(screen.getByRole('button',{name:'View information for req-detail'}));expect(await screen.findByText('Answer: Not yet provided')).toBeVisible();
 view.unmount(); role='viewer'; render(<App/>); await screen.findByText('req-detail'); expect(screen.queryByRole('button',{name:'View information for req-detail'})).toBeNull();
});

test('detail failures and stale versions do not display private content', async () => {
 let mode='http';
 vi.stubGlobal('fetch',vi.fn(async (url:RequestInfo|URL)=>{
  if(String(url)==='/api/reviewer/session')return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  if(String(url).startsWith('/api/reviewer/v2/requests/')) { if(mode==='http')return new Response('',{status:503}); if(mode==='network')throw new Error('offline'); return Response.json({id:'req-detail',state:'pending',version:4,prompt_version:1,prompt:'confirm_synthetic_eligibility',response:'yes'}); }
  return Response.json({items:[{id:'req-detail',account_id:'acct',status:'pending',version:3,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:['approve']}]});
 })); render(<App/>);const button=await screen.findByRole('button',{name:'View information for req-detail'});
 fireEvent.click(button);expect(await screen.findByRole('alert')).toHaveTextContent('Unable to load request information.');
 mode='network';fireEvent.click(button);expect(await screen.findByRole('alert')).toHaveTextContent('Unable to load request information.');
 mode='stale';fireEvent.click(button);await waitFor(()=>expect(screen.getByRole('alert')).toHaveTextContent('Request changed.'));expect(screen.queryByText('Answer: Yes')).toBeNull();
});

test('a slower detail cannot replace a newer selection', async () => {
 let finish!: (r:Response)=>void;const slow=new Promise<Response>(resolve=>{finish=resolve});
 vi.stubGlobal('fetch',vi.fn(async (url:RequestInfo|URL)=>{
  if(String(url)==='/api/reviewer/session')return Response.json({id:'reviewer',roles:['agency-admin'],csrf:'token'});
  if(String(url)==='/api/reviewer/v2/requests/first')return slow;
  if(String(url)==='/api/reviewer/v2/requests/second')return Response.json({id:'second',state:'pending',version:1,prompt_version:0,prompt:'',response:''});
  return Response.json({items:['first','second'].map(id=>({id,account_id:'acct',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:[]}))});
 }));render(<App/>);fireEvent.click(await screen.findByRole('button',{name:'View information for first'}));fireEvent.click(screen.getByRole('button',{name:'View information for second'}));
 expect(await screen.findByText('Prompt: None')).toBeVisible();finish(Response.json({id:'first',state:'pending',version:1,prompt_version:1,prompt:'confirm_synthetic_eligibility',response:'yes'}));
 await waitFor(()=>expect(screen.queryByText('Answer: Yes')).toBeNull());expect(screen.getByText('Prompt: None')).toBeVisible();
});
