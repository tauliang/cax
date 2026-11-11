import "@testing-library/jest-dom/vitest";
import { afterEach } from "vitest";
import { cleanup } from "@testing-library/react";
afterEach(() => { cleanup(); sessionStorage.clear(); vi.useRealTimers(); });

import { render, screen, fireEvent, waitFor, act } from '@testing-library/react';
import { expect, test, vi } from 'vitest';
import App from './App';

test('reviewer signs in, sees a scoped queue and logs out', async () => {
 const fetcher = vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
  if (String(url).endsWith('/session') && !init) return new Response('', {status:401});
  if (String(url).endsWith('/session') && init?.method === 'POST') return Response.json({id:'reviewer', roles:['reviewer'], csrf:'token'});
  if (String(url).includes('/requests')) return Response.json({items:[{id:'req-1',account_id:'acct-1',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:86400,actions:['approve','deny']}]});
  return new Response(null,{status:204});
 }); stubReviewerFetch(fetcher);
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
 }); stubReviewerFetch(fetcher); render(<App />);
 expect(await screen.findByText('req-2')).toBeTruthy();
 fireEvent.click(screen.getByRole('button',{name:'Next page'}));
 await waitFor(()=>expect(fetcher).toHaveBeenCalledWith(expect.stringContaining('cursor=req-2'),expect.objectContaining({headers:{'X-CSRF-Token':'token'}})));
 fireEvent.change(screen.getByLabelText('Status'),{target:{value:'pending'}});
 await waitFor(()=>expect(fetcher).toHaveBeenCalledWith(expect.stringContaining('status=pending'),expect.objectContaining({headers:{'X-CSRF-Token':'token'}})));
 fireEvent.click(screen.getByRole('button',{name:'Approve'}));
 await waitFor(()=>expect(fetcher).toHaveBeenCalledWith('/api/reviewer/v2/requests/req-2/decision',expect.objectContaining({method:'POST'})));
});

const reviewerQueueItem = {
 account_id: 'synthetic-account',
 version: 1,
 created_at: '2026-10-31T00:00:00Z',
 age_seconds: 5,
 actions: [],
};

const ttlHeader = 'X-CAX-Reviewer-Session-TTL-Ms';

function stubReviewerFetch(fetcher: typeof fetch) {
 vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
  const response = await fetcher(input, init);
  if (response.status !== 401 && init?.method !== 'DELETE') {
   if (!response.headers) Object.defineProperty(response, 'headers', {value: new Headers()});
   response.headers.set(ttlHeader, '900000');
  }
  return response;
 });
}

function timedResponse(data: unknown, remainingMs: number) {
 return Response.json(data, {headers: {[ttlHeader]: String(remainingMs)}});
}

test('idle expiry clears loaded reviewer data and announces sign-in without a request', async () => {
 vi.useFakeTimers({toFake: ['Date', 'performance', 'setTimeout', 'clearTimeout']});
 const fetcher = vi.fn(async (url: RequestInfo | URL) => {
  const path = String(url);
  if (path === '/api/reviewer/session') {
   return timedResponse({id: 'reviewer', roles: ['reviewer'], csrf: 'token'}, 900_000);
  }
  if (path === '/api/reviewer/v2/requests/private-request') {
   return timedResponse({
    id: 'private-request', version: 1, prompt_version: 1, prompt: 'confirm_synthetic_eligibility', response: 'yes',
   }, 900_000);
  }
  return timedResponse({items: [{...reviewerQueueItem, id: 'private-request', status: 'pending'}]}, 900_000);
 });
 vi.stubGlobal('fetch', fetcher);
 await act(async () => { render(<App />); });
 await act(async () => { fireEvent.click(screen.getByRole('button', {name: 'View information for private-request'})); });
 expect(screen.getByText('Answer: Yes')).toBeVisible();
 await act(async () => { vi.advanceTimersByTime(900_000); });
 expect(screen.queryByText('private-request')).not.toBeInTheDocument();
 expect(screen.queryByText('Answer: Yes')).not.toBeInTheDocument();
 expect(screen.getByRole('status')).toHaveTextContent('Your reviewer session expired.');
 expect(screen.getByRole('button', {name: 'Sign in'})).toBeVisible();
 expect(fetcher).toHaveBeenCalledTimes(3);
});

test('refocusing a tab after the server cap clears its data before its timer fires', async () => {
 vi.useFakeTimers({toFake: ['Date', 'performance', 'setTimeout', 'clearTimeout']});
 vi.stubGlobal('fetch', vi.fn(async (url: RequestInfo | URL) =>
  String(url) === '/api/reviewer/session'
   ? timedResponse({id: 'reviewer', roles: ['reviewer'], csrf: 'token'}, 4_000)
   : timedResponse({items: [{...reviewerQueueItem, id: 'private-request', status: 'pending'}]}, 4_000)
 ));
 await act(async () => { render(<App />); });
 expect(screen.getByText('private-request')).toBeVisible();
 vi.setSystemTime(Date.now() + 4_001);
 fireEvent(window, new Event('focus'));
 expect(screen.queryByText('private-request')).not.toBeInTheDocument();
 expect(screen.getByRole('button', {name: 'Sign in'})).toBeVisible();
});

test('a delayed response from an expired reviewer cannot extend a replacement session', async () => {
 vi.useFakeTimers({toFake: ['Date', 'performance', 'setTimeout', 'clearTimeout']});
 let releaseOld!: (response: Response) => void;
 vi.stubGlobal('fetch', vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
  const path = String(url);
  if (path === '/api/reviewer/session') {
   return init?.method === 'POST'
    ? timedResponse({id: 'second', roles: ['reviewer'], csrf: 'two'}, 4_000)
    : timedResponse({id: 'first', roles: ['reviewer'], csrf: 'one'}, 2_000);
  }
  if (path.includes('status=pending')) return new Promise<Response>(resolve => { releaseOld = resolve; });
  const id = new Headers(init?.headers).get('X-CSRF-Token') === 'one' ? 'first-request' : 'second-request';
  return timedResponse({items: [{...reviewerQueueItem, id, status: 'pending'}]}, id === 'first-request' ? 2_000 : 4_000);
 }));
 await act(async () => { render(<App />); });
 expect(screen.getByText('first-request')).toBeVisible();
 fireEvent.change(screen.getByLabelText('Status'), {target: {value: 'pending'}});
 await act(async () => { vi.advanceTimersByTime(2_000); });
 fireEvent.change(screen.getByLabelText('Reviewer ID'), {target: {value: 'second'}});
 fireEvent.change(screen.getByLabelText('Password'), {target: {value: 'secret'}});
 await act(async () => { fireEvent.click(screen.getByRole('button', {name: 'Sign in'})); });
 expect(screen.getByText('second-request')).toBeVisible();
 await act(async () => { releaseOld(timedResponse({items: [{...reviewerQueueItem, id: 'first-request', status: 'pending'}]}, 900_000)); });
 expect(screen.queryByText('first-request')).not.toBeInTheDocument();
 expect(screen.getByText('second-request')).toBeVisible();
 await act(async () => { vi.advanceTimersByTime(4_000); });
 expect(screen.queryByText('second-request')).not.toBeInTheDocument();
 expect(screen.getByRole('button', {name: 'Sign in'})).toBeVisible();
});

test('a reviewer session without a lifetime header never loads private data', async () => {
 const fetcher = vi.fn(async (url: RequestInfo | URL) => String(url) === '/api/reviewer/session'
  ? Response.json({id: 'reviewer', roles: ['reviewer'], csrf: 'token'})
  : Response.json({items: []}));
 vi.stubGlobal('fetch', fetcher);
 await act(async () => { render(<App />); });
 expect(screen.queryByRole('heading', {name: 'Requests'})).not.toBeInTheDocument();
 expect(screen.getByRole('button', {name: 'Sign in'})).toBeVisible();
 expect(fetcher).toHaveBeenCalledOnce();
});

test('a late queue body cannot replace the selected filter rows or cursor', async () => {
 let finishPending!: (value: unknown) => void;
 const pendingBody = vi.fn(() => new Promise(resolve => { finishPending = resolve; }));
 const fetcher = vi.fn(async (url: RequestInfo | URL) => {
  const path = String(url);
  if (path === '/api/reviewer/session') {
   return Response.json({id: 'reviewer', roles: ['reviewer'], csrf: 'token'});
  }
  if (path.includes('status=pending')) {
   return {ok: true, json: pendingBody} as unknown as Response;
  }
  if (path.includes('status=denied')) {
   return Response.json({
    items: [{...reviewerQueueItem, id: 'denied-request', status: 'denied'}],
    next_cursor: 'denied-next',
   });
  }
  return Response.json({items: []});
 });
 stubReviewerFetch(fetcher);
 render(<App />);
 const filter = await screen.findByLabelText('Status');
 fireEvent.change(filter, {target: {value: 'pending'}});
 await waitFor(() => expect(pendingBody).toHaveBeenCalledOnce());
 fireEvent.change(filter, {target: {value: 'denied'}});
 expect(await screen.findByText('denied-request')).toBeVisible();

 await act(async () => finishPending({
  items: [{...reviewerQueueItem, id: 'pending-request', status: 'pending'}],
  next_cursor: 'pending-next',
 }));
 expect(filter).toHaveValue('denied');
 expect(screen.queryByText('pending-request')).not.toBeInTheDocument();
 expect(screen.getByText('denied-request')).toBeVisible();
 fireEvent.click(screen.getByRole('button', {name: 'Next page'}));
 expect(fetcher).toHaveBeenLastCalledWith(
  '/api/reviewer/requests?status=denied&cursor=denied-next',
  {headers: {'X-CSRF-Token': 'token'}},
 );
});

test('an older filter failure cannot offer a retry for the current queue', async () => {
 let finishPending!: (response: Response) => void;
 const pending = new Promise<Response>(resolve => { finishPending = resolve; });
 stubReviewerFetch(vi.fn(async (url: RequestInfo | URL) => {
  const path = String(url);
  if (path === '/api/reviewer/session') {
   return Response.json({id: 'reviewer', roles: ['reviewer'], csrf: 'token'});
  }
  if (path.includes('status=pending')) return pending;
  if (path.includes('status=denied')) {
   return Response.json({items: [{...reviewerQueueItem, id: 'denied-request', status: 'denied'}]});
  }
  return Response.json({items: []});
 }));
 render(<App />);
 const filter = await screen.findByLabelText('Status');
 fireEvent.change(filter, {target: {value: 'pending'}});
 fireEvent.change(filter, {target: {value: 'denied'}});
 expect(await screen.findByText('denied-request')).toBeVisible();
 await act(async () => finishPending(new Response(null, {status: 503})));
 expect(screen.queryByRole('alert')).not.toBeInTheDocument();
 expect(screen.queryByRole('button', {name: 'Retry loading requests'})).not.toBeInTheDocument();
});

test.each([204, 409])('a decision returning %i refreshes the filter selected while it was in flight', async status => {
 let finishDecision!: (response: Response) => void;
 const decision = new Promise<Response>(resolve => { finishDecision = resolve; });
 const queueFilters: string[] = [];
 stubReviewerFetch(vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
  const path = String(url);
  if (path === '/api/reviewer/session') {
   return Response.json({id: 'reviewer', roles: ['reviewer'], csrf: 'token'});
  }
  if (init?.method === 'POST') return decision;
  const filter = new URL(path, 'https://reviewer.example').searchParams.get('status') ?? '';
  queueFilters.push(filter);
  if (filter === 'pending') {
   return Response.json({items: [{
    ...reviewerQueueItem, id: 'pending-request', status: 'pending', actions: ['approve'],
   }]});
  }
  if (filter === 'denied') {
   return Response.json({items: [{...reviewerQueueItem, id: 'denied-request', status: 'denied'}]});
  }
  return Response.json({items: []});
 }));
 render(<App />);
 const filter = await screen.findByLabelText('Status');
 fireEvent.change(filter, {target: {value: 'pending'}});
 fireEvent.click(await screen.findByRole('button', {name: 'Approve'}));
 fireEvent.change(filter, {target: {value: 'denied'}});
 expect(await screen.findByText('denied-request')).toBeVisible();

 await act(async () => finishDecision(status === 204
  ? new Response(null, {status})
  : Response.json({id: 'pending-request', state: 'denied', version: 2}, {status})));
 expect(queueFilters).toEqual(['', 'pending', 'denied', 'denied']);
 expect(filter).toHaveValue('denied');
 expect(screen.getByText('denied-request')).toBeVisible();
 expect(screen.queryByText('pending-request')).not.toBeInTheDocument();
});

test('reports sign-in and queue failures', async () => {
 const fetcher=vi.fn(async (_url:RequestInfo|URL,init?:RequestInit)=>new Response('',{status:init?.method==='POST'?401:503})); stubReviewerFetch(fetcher); render(<App />);
 fireEvent.change(await screen.findByLabelText('Reviewer ID'),{target:{value:'reviewer'}});fireEvent.change(screen.getByLabelText('Password'),{target:{value:'wrong'}});fireEvent.click(screen.getByRole('button',{name:'Sign in'}));
 expect(await screen.findByRole('alert')).toHaveTextContent('Sign in failed.');
});

test('reports a failed queue and a failed decision', async () => {
 let count=0;
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(String(url).endsWith('/session')) return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  if(init?.method==='POST') return new Response('',{status:403});
  if(++count===1) return new Response('',{status:503});
  return Response.json({items:[{id:'req-3',account_id:'acct-3',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:86400,actions:['deny']}]});
 })); render(<App />);
 expect(await screen.findByRole('alert')).toHaveTextContent('Unable to load requests.');
 fireEvent.change(screen.getByLabelText('Status'),{target:{value:'pending'}});
 fireEvent.click(await screen.findByRole('button',{name:'Deny'}));
 await waitFor(()=>expect(screen.getByRole('alert')).toHaveTextContent('Decision failed.'));
});

test('reports a network failure when restoring a session', async () => {
 stubReviewerFetch(vi.fn().mockRejectedValue(new Error('offline'))); render(<App />);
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
 });stubReviewerFetch(fetcher);render(<App />);
 fireEvent.click(await screen.findByRole('button',{name:'Sign out'}));
 expect(await screen.findByRole('alert')).toHaveTextContent('Sign out failed');
 expect(screen.queryByRole('button',{name:'Sign in'})).toBeNull();
 expect(screen.queryByRole('heading',{name:'Requests'})).toBeNull();
 finishQueue(Response.json({items:[{id:'late-secret',account_id:'acct',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:['approve']}]}));
 await waitFor(()=>expect(screen.queryByText('late-secret')).toBeNull());
 expect(screen.queryByRole('button',{name:'Approve'})).toBeNull();
 fireEvent.click(screen.getByRole('button',{name:'Retry sign out'}));
 expect(await screen.findByRole('button',{name:'Sign in'})).toBeTruthy();
 expect(fetcher.mock.calls.filter(([,init])=>init?.method==='DELETE')).toHaveLength(2);
});

test('a rejected logout remains retryable after a network failure', async () => {
 let calls=0;
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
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
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(String(url).endsWith('/session') && !init)return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  if(init?.method==='DELETE')return new Response(null,{status:204});
  if(init?.method==='POST')return pending;
  queues++;return Response.json({items:[{id:'req-late',account_id:'acct',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:['approve']}]});
 }));render(<App />);fireEvent.click(await screen.findByRole('button',{name:'Approve'}));fireEvent.click(screen.getByRole('button',{name:'Sign out'}));
 expect(await screen.findByRole('button',{name:'Sign in'})).toBeTruthy();finish(new Response(null,{status:204}));
 await waitFor(()=>expect(screen.queryByText('req-late')).toBeNull());expect(queues).toBe(1);
});

test('reload after failed logout preserves the revocation retry and does not restore the session', async () => {
 let deletes=0,restores=0;
 const fetcher=vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(String(url).endsWith('/session') && !init){restores++;return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'})}
  if(init?.method==='DELETE')return ++deletes===1?new Response('',{status:503}):new Response(null,{status:204});
  return Response.json({items:[]});
 });stubReviewerFetch(fetcher);const first=render(<App />);fireEvent.click(await screen.findByRole('button',{name:'Sign out'}));
 expect(await screen.findByRole('alert')).toHaveTextContent('Sign out failed');first.unmount();render(<App />);
 expect(await screen.findByRole('button',{name:'Retry sign out'})).toBeTruthy();expect(screen.queryByRole('heading',{name:'Requests'})).toBeNull();expect(restores).toBe(1);
 fireEvent.click(screen.getByRole('button',{name:'Retry sign out'}));expect(await screen.findByRole('button',{name:'Sign in'})).toBeTruthy();
});

test('a retry accepts an already absent session after a lost logout response', async () => {
 let deletes=0;stubReviewerFetch(vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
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
 stubReviewerFetch(fetcher); render(<App/>);
 fireEvent.click(await screen.findByRole('button',{name:'Request information'}));
 await waitFor(()=>expect(fetcher).toHaveBeenCalledWith('/api/reviewer/v2/requests/req-3/decision',expect.objectContaining({method:'POST',body:expect.stringContaining('"expected_version":1')})));
});

test('reviewer opens current structured answer and versions', async () => {
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL)=>{
  if(String(url)==='/api/reviewer/session') return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  if(String(url)==='/api/reviewer/v2/requests/req-detail') return Response.json({id:'req-detail',state:'pending',version:3,prompt_version:1,prompt:'confirm_synthetic_eligibility',response:'yes'});
  return Response.json({items:[{id:'req-detail',account_id:'acct',status:'pending',version:3,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:['approve']}]});
 })); render(<App/>); fireEvent.click(await screen.findByRole('button',{name:'View information for req-detail'}));
 expect(await screen.findByText('Answer: Yes')).toBeVisible(); expect(screen.getByText('Prompt version: 1')).toBeVisible(); expect(screen.getByText('Request version: 3')).toBeVisible();
});

test('detail arriving after logout cannot restore a private answer', async () => {
 let finish!: (r:Response)=>void; const pending=new Promise<Response>(resolve=>{finish=resolve});
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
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
 }); stubReviewerFetch(fetcher);const view=render(<App/>); fireEvent.click(await screen.findByRole('button',{name:'View information for req-detail'})); expect(await screen.findByText('Answer: No')).toBeVisible();
 answer='';fireEvent.click(screen.getByRole('button',{name:'View information for req-detail'}));expect(await screen.findByText('Answer: Not yet provided')).toBeVisible();
 view.unmount(); role='viewer'; render(<App/>); await screen.findByText('req-detail'); expect(screen.queryByRole('button',{name:'View information for req-detail'})).toBeNull();
});

test('detail failures and stale versions do not display private content', async () => {
 let mode='http';
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL)=>{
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
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL)=>{
  if(String(url)==='/api/reviewer/session')return Response.json({id:'reviewer',roles:['agency-admin'],csrf:'token'});
  if(String(url)==='/api/reviewer/v2/requests/first')return slow;
  if(String(url)==='/api/reviewer/v2/requests/second')return Response.json({id:'second',state:'pending',version:1,prompt_version:0,prompt:'',response:''});
  return Response.json({items:['first','second'].map(id=>({id,account_id:'acct',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:[]}))});
 }));render(<App/>);fireEvent.click(await screen.findByRole('button',{name:'View information for first'}));fireEvent.click(screen.getByRole('button',{name:'View information for second'}));
 expect(await screen.findByText('Prompt: None')).toBeVisible();finish(Response.json({id:'first',state:'pending',version:1,prompt_version:1,prompt:'confirm_synthetic_eligibility',response:'yes'}));
 await waitFor(()=>expect(screen.queryByText('Answer: Yes')).toBeNull());expect(screen.getByText('Prompt: None')).toBeVisible();
});

test('a restored history entry clears reviewer data and revalidates the session', async () => {
 let restore=0;
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL)=>{
  if(String(url)==='/api/reviewer/session') return ++restore===1 ? Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'}) : new Response('',{status:401});
  return Response.json({items:[{id:'private-request',account_id:'private-account',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:[]}]});
 }));
 render(<App/>);expect(await screen.findByText('private-request')).toBeVisible();
 fireEvent(window,new PageTransitionEvent('pageshow',{persisted:true}));
 expect(await screen.findByRole('button',{name:'Sign in'})).toBeVisible();
 expect(screen.queryByText('private-request')).toBeNull();
 expect(screen.getByRole('status')).toHaveTextContent('session');
});

test('an expired reviewer session clears the queue and announces recovery', async () => {
 let queue=0;
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL)=>{
  if(String(url)==='/api/reviewer/session')return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  return ++queue===1?Response.json({items:[{id:'private-request',account_id:'acct',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:[]}]}):new Response('',{status:401});
 }));
 render(<App/>);expect(await screen.findByText('private-request')).toBeVisible();
 fireEvent.change(screen.getByLabelText('Status'),{target:{value:'pending'}});
 expect(await screen.findByRole('button',{name:'Sign in'})).toBeVisible();
 expect(screen.queryByText('private-request')).toBeNull();
 expect(screen.getByRole('status')).toHaveTextContent('session');
});

test('sign-in error is associated with both credential fields', async () => {
 stubReviewerFetch(vi.fn(async (_:RequestInfo|URL,init?:RequestInit)=>new Response('',{status:init?.method==='POST'?401:503})));
 render(<App/>);fireEvent.change(await screen.findByLabelText('Reviewer ID'),{target:{value:'reviewer'}});fireEvent.change(screen.getByLabelText('Password'),{target:{value:'wrong'}});fireEvent.click(screen.getByRole('button',{name:'Sign in'}));
 const error=await screen.findByRole('alert');expect(error).toHaveTextContent('Sign in failed.');
 expect(screen.getByLabelText('Reviewer ID')).toHaveAccessibleDescription('Sign in failed. Check your credentials or connection, then try again.');
 expect(screen.getByLabelText('Password')).toHaveAccessibleDescription('Sign in failed. Check your credentials or connection, then try again.');
});

test('restoring an active reviewer session reloads its current queue', async () => {
 let queues=0;
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL)=>String(url)==='/api/reviewer/session'?Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'}):Response.json({items:[{id:++queues===1?'old-request':'current-request',account_id:'acct',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:[]}]})));
 render(<App/>);await screen.findByText('old-request');
 fireEvent(window,new PageTransitionEvent('pagehide',{persisted:true}));expect(screen.queryByText('old-request')).toBeNull();
 fireEvent(window,new PageTransitionEvent('pageshow',{persisted:true}));
 expect(await screen.findByText('current-request')).toBeVisible();expect(screen.queryByText('old-request')).toBeNull();
});

test('a failed session check on history return stays private', async () => {
 let sessions=0;stubReviewerFetch(vi.fn(async (url:RequestInfo|URL)=>{
  if(String(url)==='/api/reviewer/session'){if(++sessions>1)throw new Error('offline');return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'})}
  return Response.json({items:[{id:'private-request',account_id:'acct',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:[]}]});
 }));render(<App/>);await screen.findByText('private-request');fireEvent(window,new PageTransitionEvent('pagehide',{persisted:true}));fireEvent(window,new PageTransitionEvent('pageshow',{persisted:true}));
 await waitFor(()=>expect(screen.getByRole('status')).toHaveTextContent('Unable to check'));expect(screen.queryByText('private-request')).toBeNull();
});

test('sign out clears the entered reviewer identifier', async()=>{
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(String(url)==='/api/reviewer/session'&&!init)return new Response('',{status:401});
  if(init?.method==='POST')return Response.json({id:'reviewer',roles:['viewer'],csrf:'token'});
  if(init?.method==='DELETE')return new Response(null,{status:204});
  return Response.json({items:[]});
 }));render(<App/>);fireEvent.change(await screen.findByLabelText('Reviewer ID'),{target:{value:'private-reviewer'}});fireEvent.change(screen.getByLabelText('Password'),{target:{value:'password'}});fireEvent.click(screen.getByRole('button',{name:'Sign in'}));fireEvent.click(await screen.findByRole('button',{name:'Sign out'}));expect(await screen.findByLabelText('Reviewer ID')).toHaveValue('');
});

test('each successive decision changes the live announcement',async()=>{
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(String(url)==='/api/reviewer/session')return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  if(init?.method==='POST')return new Response(null,{status:204});
  return Response.json({items:[{id:'request',account_id:'acct',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:['request_information','approve']}]});
 }));render(<App/>);fireEvent.click(await screen.findByRole('button',{name:'Request information'}));const status=screen.getAllByRole('status')[0];await waitFor(()=>expect(status).toHaveTextContent('Decision recorded'));
 const changes:string[]=[];const observer=new MutationObserver(()=>changes.push(status.textContent||''));observer.observe(status,{childList:true,subtree:true,characterData:true});fireEvent.click(screen.getByRole('button',{name:'Approve'}));await waitFor(()=>expect(changes).toContain('Decision recorded. The request queue has been refreshed.'));expect(changes).toContain('');observer.disconnect();
});

test('an old grant 401 cannot expire a restored reviewer session',async()=>{
 let finish!:(r:Response)=>void;let sessions=0;stubReviewerFetch(vi.fn(async (url:RequestInfo|URL)=>{
  if(String(url)==='/api/reviewer/session')return Response.json({id:++sessions===1?'old-reviewer':'new-reviewer',roles:['reviewer'],csrf:sessions===1?'old':'new'});
  if(String(url).includes('/grants'))return new Promise<Response>(resolve=>{finish=resolve});
  return Response.json({items:[]});
 }));render(<App/>);fireEvent.click(await screen.findByRole('button',{name:'Load grants and reviews'}));fireEvent(window,new PageTransitionEvent('pagehide',{persisted:true}));fireEvent(window,new PageTransitionEvent('pageshow',{persisted:true}));expect(await screen.findByText('Signed in as new-reviewer')).toBeVisible();
 await act(async()=>{finish(new Response('',{status:401}));await Promise.resolve()});expect(screen.getByText('Signed in as new-reviewer')).toBeVisible();
});

test('a current grant-list 401 expires the active reviewer session',async()=>{
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL)=>{
  if(String(url)==='/api/reviewer/session')return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  if(String(url).includes('/grants'))return new Response('',{status:401});
  return Response.json({items:[]});
 }));render(<App/>);fireEvent.click(await screen.findByRole('button',{name:'Load grants and reviews'}));expect(await screen.findByRole('button',{name:'Sign in'})).toBeVisible();expect(screen.getByRole('status')).toHaveTextContent('session expired');
});

test('rejected sign in clears the password and offers retry', async () => {
 stubReviewerFetch(vi.fn(async (_url:RequestInfo|URL,init?:RequestInit)=>{if(init?.method==='POST')throw new Error('offline');return new Response('',{status:401})}));
 render(<App/>);fireEvent.change(await screen.findByLabelText('Reviewer ID'),{target:{value:'reviewer'}});fireEvent.change(screen.getByLabelText('Password'),{target:{value:'secret'}});fireEvent.click(screen.getByRole('button',{name:'Sign in'}));
 expect(await screen.findByRole('alert')).toHaveTextContent('Sign in failed');expect(screen.getByLabelText('Password')).toHaveValue('');
});

test('queue parse failure offers an explicit retry', async () => {
 let calls=0;stubReviewerFetch(vi.fn(async (url:RequestInfo|URL)=>String(url)==='/api/reviewer/session'?Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'}):++calls===1?new Response('invalid',{status:200}):Response.json({items:[]})));
 render(<App/>);expect(await screen.findByRole('alert')).toHaveTextContent('Unable to load requests');fireEvent.click(screen.getByRole('button',{name:'Retry loading requests'}));await waitFor(()=>expect(calls).toBe(2));
});

test('lost decision response requires explicit retry with identical payload', async () => {
 const bodies:string[]=[];let committed=0;
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(String(url)==='/api/reviewer/session')return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  if(init?.method==='POST'){bodies.push(String(init.body));if(bodies.length===1){committed++;throw new Error('response lost')}return Response.json({id:'req',state:'approved',version:2})}
  if (String(url) === '/api/reviewer/v2/requests/req') return Response.json({id:'req',version:1,prompt_version:1,prompt:'confirm_synthetic_eligibility',response:'yes'});
  return Response.json({items:[{id:'req',account_id:'acct',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:['approve','deny']}]});
 }));render(<App/>);fireEvent.click(await screen.findByRole('button',{name:'Approve'}));expect(await screen.findByRole('alert')).toHaveTextContent('outcome is unknown');expect(bodies).toHaveLength(1);expect(screen.getByRole('button',{name:'Deny'})).toBeDisabled();
 fireEvent.click(screen.getByRole('button',{name:'View information for req'}));
 expect(await screen.findByText('Answer: Yes')).toBeVisible();
 fireEvent.click(screen.getByRole('button',{name:'Retry decision'}));await waitFor(()=>expect(bodies).toHaveLength(2));expect(bodies[1]).toBe(bodies[0]);expect(committed).toBe(1);expect(await screen.findByText(/Decision recorded/)).toBeVisible();
});

test('duplicate login submission is blocked until failure, then retry succeeds', async () => {
 let rejectFirst!:(error:Error)=>void;let logins=0;
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(init?.method==='POST'){if(++logins===1)return new Promise<Response>((_,reject)=>{rejectFirst=reject});return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'})}
  if(String(url)==='/api/reviewer/session')return new Response('',{status:401});return Response.json({items:[]});
 }));render(<App/>);fireEvent.change(await screen.findByLabelText('Reviewer ID'),{target:{value:'reviewer'}});fireEvent.change(screen.getByLabelText('Password'),{target:{value:'secret'}});fireEvent.click(screen.getByRole('button',{name:'Sign in'}));
 expect(screen.getByRole('button',{name:'Sign in'})).toBeDisabled();fireEvent.submit(screen.getByRole('button',{name:'Sign in'}).closest('form')!);expect(logins).toBe(1);
 await act(async()=>{rejectFirst(new Error('offline'));await Promise.resolve()});expect(await screen.findByRole('alert')).toHaveTextContent('Sign in failed');expect(screen.getByRole('button',{name:'Sign in'})).toBeEnabled();
 fireEvent.change(screen.getByLabelText('Password'),{target:{value:'secret'}});fireEvent.click(screen.getByRole('button',{name:'Sign in'}));expect(await screen.findByText('Signed in as reviewer')).toBeVisible();expect(logins).toBe(2);
});

test('a pending queue cannot hold the sign-in lock after logout', async () => {
 let finishQueue!:(r:Response)=>void;let posts=0;
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(init?.method==='DELETE')return new Response(null,{status:204});
  if(init?.method==='POST'){posts++;return Response.json({id:'reviewer',roles:['viewer'],csrf:'token'})}
  if(String(url)==='/api/reviewer/session')return new Response('',{status:401});
  return new Promise<Response>(resolve=>{finishQueue=resolve});
 }));render(<App/>);fireEvent.change(await screen.findByLabelText('Reviewer ID'),{target:{value:'reviewer'}});fireEvent.change(screen.getByLabelText('Password'),{target:{value:'secret'}});fireEvent.click(screen.getByRole('button',{name:'Sign in'}));fireEvent.click(await screen.findByRole('button',{name:'Sign out'}));expect(await screen.findByRole('button',{name:'Sign in'})).toBeEnabled();
 fireEvent.change(screen.getByLabelText('Reviewer ID'),{target:{value:'reviewer'}});fireEvent.change(screen.getByLabelText('Password'),{target:{value:'secret'}});fireEvent.click(screen.getByRole('button',{name:'Sign in'}));await waitFor(()=>expect(posts).toBe(2));finishQueue(Response.json({items:[]}));
});


test('malformed decision response is unknown and retries the same operation', async () => {
 const bodies:string[]=[];stubReviewerFetch(vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(String(url)==='/api/reviewer/session')return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  if(init?.method==='POST'){bodies.push(String(init.body));return bodies.length===1?new Response('invalid',{status:200}):Response.json({id:'req',state:'approved',version:2})}
  return Response.json({items:[{id:'req',account_id:'acct',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:['approve']}]});
 }));render(<App/>);fireEvent.click(await screen.findByRole('button',{name:'Approve'}));expect(await screen.findByRole('alert')).toHaveTextContent('outcome is unknown');fireEvent.click(screen.getByRole('button',{name:'Retry decision'}));await waitFor(()=>expect(bodies).toHaveLength(2));expect(bodies[1]).toBe(bodies[0]);
});

test('unreadable login response clears credentials and permits a new attempt', async () => {
 let attempts=0;stubReviewerFetch(vi.fn(async (_url:RequestInfo|URL,init?:RequestInit)=>{
  if(init?.method==='POST')return ++attempts===1?new Response('invalid',{status:200}):Response.json({id:'reviewer',roles:['viewer'],csrf:'token'});
  if(attempts===0)return new Response('',{status:401});return Response.json({items:[]});
 }));render(<App/>);fireEvent.change(await screen.findByLabelText('Reviewer ID'),{target:{value:'reviewer'}});fireEvent.change(screen.getByLabelText('Password'),{target:{value:'secret'}});fireEvent.click(screen.getByRole('button',{name:'Sign in'}));expect(await screen.findByRole('alert')).toHaveTextContent('Sign in failed');expect(screen.getByLabelText('Password')).toHaveValue('');fireEvent.change(screen.getByLabelText('Password'),{target:{value:'secret'}});fireEvent.click(screen.getByRole('button',{name:'Sign in'}));expect(await screen.findByText('Signed in as reviewer')).toBeVisible();
});

test('queue network failure after logout cannot display an error or private data', async () => {
 let rejectQueue!:(e:Error)=>void;stubReviewerFetch(vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(init?.method==='DELETE')return new Response(null,{status:204});if(String(url)==='/api/reviewer/session')return Response.json({id:'reviewer',roles:['viewer'],csrf:'token'});return new Promise<Response>((_,reject)=>{rejectQueue=reject});
 }));render(<App/>);fireEvent.click(await screen.findByRole('button',{name:'Sign out'}));await screen.findByRole('button',{name:'Sign in'});await act(async()=>{rejectQueue(new Error('offline'));await Promise.resolve()});expect(screen.queryByRole('alert')).toBeNull();expect(screen.queryByRole('heading',{name:'Requests'})).toBeNull();
});

test('server error during decision retains the same retry payload', async () => {
 const bodies:string[]=[];stubReviewerFetch(vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(String(url)==='/api/reviewer/session')return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  if(init?.method==='POST'){bodies.push(String(init.body));return bodies.length===1?new Response('',{status:503}):Response.json({id:'req',state:'approved',version:2})}
  return Response.json({items:[{id:'req',account_id:'acct',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:['approve']}]});
 }));render(<App/>);fireEvent.click(await screen.findByRole('button',{name:'Approve'}));expect(await screen.findByRole('alert')).toHaveTextContent('outcome is unknown');fireEvent.click(screen.getByRole('button',{name:'Retry decision'}));await waitFor(()=>expect(bodies).toHaveLength(2));expect(bodies[1]).toBe(bodies[0]);
});

test('unknown decision is cleared on session expiry and never replayed after a new login', async () => {
 const bodies:string[]=[];let sessions=0;
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(String(url)==='/api/reviewer/session')return ++sessions===1?Response.json({id:'first',roles:['reviewer'],csrf:'one'}):Response.json({id:'second',roles:['reviewer'],csrf:'two'});
  if(init?.method==='POST'){bodies.push(String(init.body));if(bodies.length===1)throw new Error('response lost');return new Response('',{status:401})}
  return Response.json({items:[{id:'req',account_id:'acct',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:['approve']}]});
 }));render(<App/>);fireEvent.click(await screen.findByRole('button',{name:'Approve'}));expect(await screen.findByRole('button',{name:'Retry decision'})).toBeVisible();fireEvent.click(screen.getByRole('button',{name:'Retry decision'}));expect(await screen.findByRole('button',{name:'Sign in'})).toBeVisible();
 fireEvent.change(screen.getByLabelText('Reviewer ID'),{target:{value:'second'}});fireEvent.change(screen.getByLabelText('Password'),{target:{value:'secret'}});fireEvent.click(screen.getByRole('button',{name:'Sign in'}));expect(await screen.findByText('Signed in as second')).toBeVisible();expect(screen.queryByRole('button',{name:'Retry decision'})).toBeNull();expect(bodies).toHaveLength(2);
});

test('signing out while a decision is unknown clears the retry without resubmitting', async () => {
 let decisions=0;stubReviewerFetch(vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(init?.method==='DELETE')return new Response(null,{status:204});
  if(String(url)==='/api/reviewer/session')return Response.json({id:'reviewer',roles:['reviewer'],csrf:'token'});
  if(init?.method==='POST'){decisions++;throw new Error('response lost')}
  return Response.json({items:[{id:'req',account_id:'acct',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:['approve']}]});
 }));render(<App/>);fireEvent.click(await screen.findByRole('button',{name:'Approve'}));expect(await screen.findByRole('button',{name:'Retry decision'})).toBeVisible();fireEvent.click(screen.getByRole('button',{name:'Sign out'}));await screen.findByRole('button',{name:'Sign in'});expect(screen.queryByRole('button',{name:'Retry decision'})).toBeNull();expect(screen.queryByText('req')).toBeNull();expect(decisions).toBe(1);
});

test('sign-in remains serialized until its response body has been parsed', async () => {
 let finishBody!:(session:{id:string;roles:string[];csrf:string})=>void;let calls=0;
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  if(init?.method==='POST'){calls++;return {ok:true,json:()=>new Promise(resolve=>{finishBody=resolve})} as Response}
  if(String(url)==='/api/reviewer/session')return new Response('',{status:401});return Response.json({items:[]});
 }));render(<App/>);fireEvent.change(await screen.findByLabelText('Reviewer ID'),{target:{value:'reviewer'}});fireEvent.change(screen.getByLabelText('Password'),{target:{value:'secret'}});fireEvent.click(screen.getByRole('button',{name:'Sign in'}));await waitFor(()=>expect(finishBody).toBeTypeOf('function'));
 fireEvent.submit(screen.getByRole('button',{name:'Sign in'}).closest('form')!);expect(calls).toBe(1);expect(screen.getByRole('button',{name:'Sign in'})).toBeDisabled();
 await act(async()=>{finishBody({id:'reviewer',roles:['viewer'],csrf:'token'});await Promise.resolve()});expect(await screen.findByText('Signed in as reviewer')).toBeVisible();
});

test('queue and request detail use the installed reviewer session binding',async()=>{
 const calls:Array<{url:string;token:string|null}>=[];
 stubReviewerFetch(vi.fn(async (url:RequestInfo|URL,init?:RequestInit)=>{
  const path=String(url);if(path==='/api/reviewer/session')return Response.json({id:'reviewer',roles:['reviewer'],csrf:'bound-token'});
  calls.push({url:path,token:new Headers(init?.headers).get('X-CSRF-Token')});
  if(path.startsWith('/api/reviewer/v2/requests/'))return Response.json({id:'req',state:'pending',version:1,prompt_version:0,prompt:'',response:''});
  return Response.json({items:[{id:'req',account_id:'acct',status:'pending',version:1,created_at:'2026-10-31T00:00:00Z',age_seconds:1,actions:[]}]});
 }));render(<App/>);fireEvent.click(await screen.findByRole('button',{name:'View information for req'}));await screen.findByText('Prompt: None');
 expect(calls.map(x=>x.token)).toEqual(['bound-token','bound-token']);
});
