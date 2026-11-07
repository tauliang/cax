import '@testing-library/jest-dom/vitest';
import {render,screen,fireEvent,waitFor,cleanup,act} from '@testing-library/react';
import {afterEach,test,expect,vi} from 'vitest';
import Grants from './Grants';
afterEach(cleanup);
const item={account_id:'acct',state:'active',version:2,starts_at:'2026-10-31T00:00:00Z',expires_at:'2026-11-01T00:00:00Z',review_due_at:'2026-10-31T12:00:00Z',review_state:'due',actions:['keep','suspend','revoke']};
test('loads finite grants, keeps with version/key and refreshes on conflict',async()=>{
 let posts=0;const fetcher=vi.fn(async (_:RequestInfo|URL,init?:RequestInit)=>init?.method==='POST'?new Response('',{status:++posts===1?409:200}):Response.json({items:[item],next_cursor:'acct'}));vi.stubGlobal('fetch',fetcher);
 render(<Grants request={fetch} csrf="token"/>);fireEvent.click(screen.getByRole('button',{name:'Load grants and reviews'}));
 expect(await screen.findByText('Review: due')).toBeVisible();fireEvent.click(screen.getByRole('button',{name:'keep'}));expect(await screen.findByRole('alert')).toHaveTextContent('Grant changed');
 await waitFor(()=>expect(fetcher).toHaveBeenCalledWith('/api/reviewer/v2/grants/acct/decision',expect.objectContaining({body:expect.stringContaining('"expected_version":2')})));
 fireEvent.click(screen.getByRole('button',{name:'suspend'}));await waitFor(()=>expect(posts).toBe(2));fireEvent.click(screen.getByRole('button',{name:'Next grants'}));await waitFor(()=>expect(fetcher).toHaveBeenCalledWith(expect.stringContaining('cursor=acct'),expect.objectContaining({headers:{'X-CSRF-Token':'token'}})));
});
test('retains retry key after uncertainty and handles load/decision failure',async()=>{
 let calls=0;const bodies:string[]=[];vi.stubGlobal('fetch',vi.fn(async (_:RequestInfo|URL,init?:RequestInit)=>{
 if(init?.method==='POST'){bodies.push(String(init.body));if(bodies.length===1)throw new Error('offline');return new Response('',{status:503})}
 if(++calls===1)return new Response('',{status:503});return Response.json({items:[{...item,review_state:undefined}],next_cursor:''})}));
 render(<Grants request={fetch} csrf="token"/>);fireEvent.click(screen.getByRole('button',{name:'Load grants and reviews'}));expect(await screen.findByRole('alert')).toHaveTextContent('Unable to load');fireEvent.click(screen.getByRole('button',{name:'Load grants and reviews'}));fireEvent.click(await screen.findByRole('button',{name:'revoke'}));expect(await screen.findByRole('alert')).toHaveTextContent('Decision failed');fireEvent.click(screen.getByRole('button',{name:'revoke'}));await waitFor(()=>expect(bodies).toHaveLength(2));expect(bodies[0]).toBe(bodies[1]);
});
test('ignores a late grant list after sign out',async()=>{
 let finish!:(r:Response)=>void;vi.stubGlobal('fetch',vi.fn(()=>new Promise<Response>(r=>{finish=r})));
 const {unmount}=render(<Grants request={fetch} csrf="token"/>);fireEvent.click(screen.getByRole('button',{name:'Load grants and reviews'}));unmount();finish(Response.json({items:[item]}));await Promise.resolve();expect(screen.queryByText('acct')).toBeNull();
});

test('expired sessions from grant list and decision clear the reviewer session',async()=>{
 let mode='list';const expired=vi.fn();vi.stubGlobal('fetch',vi.fn(async (_:RequestInfo|URL,init?:RequestInit)=>{
  if(mode==='list'||init?.method==='POST')return new Response('',{status:401});return Response.json({items:[item],next_cursor:''});
 }));render(<Grants request={fetch} csrf="token" onExpired={expired}/>);fireEvent.click(screen.getByRole('button',{name:'Load grants and reviews'}));await waitFor(()=>expect(expired).toHaveBeenCalledTimes(1));
 mode='decision';fireEvent.click(screen.getByRole('button',{name:'Load grants and reviews'}));fireEvent.click(await screen.findByRole('button',{name:'keep'}));await waitFor(()=>expect(expired).toHaveBeenCalledTimes(2));
});

test('announces a completed grant decision after the list refresh',async()=>{
 vi.stubGlobal('fetch',vi.fn(async (_:RequestInfo|URL,init?:RequestInit)=>init?.method==='POST'?new Response(null,{status:204}):Response.json({items:[item],next_cursor:''})));
 render(<Grants request={fetch} csrf="token"/>);fireEvent.click(screen.getByRole('button',{name:'Load grants and reviews'}));fireEvent.click(await screen.findByRole('button',{name:'keep'}));
 expect(await screen.findByRole('status')).toHaveTextContent('Grant decision recorded');
});

test('ignores a 401 from an unmounted grant list',async()=>{
 let finish!:(r:Response)=>void;const expired=vi.fn();vi.stubGlobal('fetch',vi.fn(()=>new Promise<Response>(resolve=>{finish=resolve})));
 const view=render(<Grants request={fetch} csrf="old" onExpired={expired}/>);fireEvent.click(screen.getByRole('button',{name:'Load grants and reviews'}));view.unmount();await act(async()=>{finish(new Response('',{status:401}));await Promise.resolve()});expect(expired).not.toHaveBeenCalled();
});
test('ignores an older grant list 401 after a newer request succeeds',async()=>{
 let finish!:(r:Response)=>void;let count=0;const expired=vi.fn();vi.stubGlobal('fetch',vi.fn(()=>++count===1?new Promise<Response>(resolve=>{finish=resolve}):Promise.resolve(Response.json({items:[item],next_cursor:''}))));
 render(<Grants request={fetch} csrf="token" onExpired={expired}/>);fireEvent.click(screen.getByRole('button',{name:'Load grants and reviews'}));fireEvent.click(screen.getByRole('button',{name:'Load grants and reviews'}));await screen.findByText('Review: due');await act(async()=>{finish(new Response('',{status:401}));await Promise.resolve()});expect(expired).not.toHaveBeenCalled();
});

test('grant list sends its reviewer session binding',async()=>{
 const fetcher=vi.fn(async()=>Response.json({items:[],next_cursor:''}));vi.stubGlobal('fetch',fetcher);
 render(<Grants request={fetch} csrf="bound-token"/>);fireEvent.click(screen.getByRole('button',{name:'Load grants and reviews'}));
 await waitFor(()=>expect(fetcher).toHaveBeenCalledWith('/api/reviewer/v2/grants?cursor=',expect.objectContaining({headers:{'X-CSRF-Token':'bound-token'}})));
});
