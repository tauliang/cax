import '@testing-library/jest-dom/vitest';
import {render,screen,fireEvent,waitFor,cleanup} from '@testing-library/react';
import {afterEach,test,expect,vi} from 'vitest';
import Grants from './Grants';
afterEach(cleanup);
const item={account_id:'acct',state:'active',version:2,starts_at:'2026-10-31T00:00:00Z',expires_at:'2026-11-01T00:00:00Z',review_due_at:'2026-10-31T12:00:00Z',review_state:'due',actions:['keep','suspend','revoke']};
test('loads finite grants, keeps with version/key and refreshes on conflict',async()=>{
 let posts=0;const fetcher=vi.fn(async (_:RequestInfo|URL,init?:RequestInit)=>init?.method==='POST'?new Response('',{status:++posts===1?409:200}):Response.json({items:[item],next_cursor:'acct'}));vi.stubGlobal('fetch',fetcher);
 render(<Grants csrf="token"/>);fireEvent.click(screen.getByRole('button',{name:'Load grants and reviews'}));
 expect(await screen.findByText('Review: due')).toBeVisible();fireEvent.click(screen.getByRole('button',{name:'keep'}));expect(await screen.findByRole('alert')).toHaveTextContent('Grant changed');
 await waitFor(()=>expect(fetcher).toHaveBeenCalledWith('/api/reviewer/v2/grants/acct/decision',expect.objectContaining({body:expect.stringContaining('"expected_version":2')})));
 fireEvent.click(screen.getByRole('button',{name:'suspend'}));await waitFor(()=>expect(posts).toBe(2));fireEvent.click(screen.getByRole('button',{name:'Next grants'}));await waitFor(()=>expect(fetcher).toHaveBeenCalledWith(expect.stringContaining('cursor=acct')));
});
test('retains retry key after uncertainty and handles load/decision failure',async()=>{
 let calls=0;const bodies:string[]=[];vi.stubGlobal('fetch',vi.fn(async (_:RequestInfo|URL,init?:RequestInit)=>{
 if(init?.method==='POST'){bodies.push(String(init.body));if(bodies.length===1)throw new Error('offline');return new Response('',{status:503})}
 if(++calls===1)return new Response('',{status:503});return Response.json({items:[{...item,review_state:undefined}],next_cursor:''})}));
 render(<Grants csrf="token"/>);fireEvent.click(screen.getByRole('button',{name:'Load grants and reviews'}));expect(await screen.findByRole('alert')).toHaveTextContent('Unable to load');fireEvent.click(screen.getByRole('button',{name:'Load grants and reviews'}));fireEvent.click(await screen.findByRole('button',{name:'revoke'}));expect(await screen.findByRole('alert')).toHaveTextContent('Decision failed');fireEvent.click(screen.getByRole('button',{name:'revoke'}));await waitFor(()=>expect(bodies).toHaveLength(2));expect(bodies[0]).toBe(bodies[1]);
});
test('ignores a late grant list after sign out',async()=>{
 let finish!:(r:Response)=>void;vi.stubGlobal('fetch',vi.fn(()=>new Promise<Response>(r=>{finish=r})));
 const {unmount}=render(<Grants csrf="token"/>);fireEvent.click(screen.getByRole('button',{name:'Load grants and reviews'}));unmount();finish(Response.json({items:[item]}));await Promise.resolve();expect(screen.queryByText('acct')).toBeNull();
});
