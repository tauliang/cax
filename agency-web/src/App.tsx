import { useEffect, useRef, useState } from 'react';
import type { components } from './generated';
type Session = components['schemas']['ReviewerSession'];
type Item = components['schemas']['ReviewSummary'];
type Page = {items:Item[]; next_cursor?:string};
const pendingKey='reviewer-pending-logout';
function pendingLogout(): {csrf:string}|null {
 try {const csrf=sessionStorage.getItem(pendingKey);return csrf ? {csrf} : null} catch {return null}
}
export default function App() {
 const [session,setSession]=useState<Session|null>(null), [id,setID]=useState(''), [password,setPassword]=useState('');
 const [page,setPage]=useState<Page>({items:[]}), [status,setStatus]=useState(''), [error,setError]=useState('');
 const [revoking,setRevoking]=useState<{csrf:string}|null>(pendingLogout), [busy,setBusy]=useState(false);
 const epoch=useRef(0), blocked=useRef(revoking!==null), revokingBusy=useRef(false);
 async function queue(filter:string,cursor='') {
  if(blocked.current)return; const generation=epoch.current;
  const p=new URLSearchParams({status:filter,cursor}); const r=await fetch(`/api/reviewer/requests?${p}`);
  if(blocked.current || generation!==epoch.current)return;
  if(!r.ok){setError('Unable to load requests.');return} const data=await r.json();
  if(!blocked.current && generation===epoch.current)setPage(data);
 }
 useEffect(()=>{if(blocked.current)return;const generation=epoch.current;fetch('/api/reviewer/session').then(r=>r.ok?r.json():null).then(s=>{if(s && !blocked.current && generation===epoch.current){setSession(s);void queue('')}}).catch(()=>{if(!blocked.current && generation===epoch.current)setError('Unable to connect.')})},[]);
 async function login(e:React.FormEvent) {
  e.preventDefault();if(blocked.current)return;const generation=epoch.current;setError('');
  const r=await fetch('/api/reviewer/session',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id,password})});setPassword('');
  if(blocked.current || generation!==epoch.current)return;
  if(!r.ok){setError('Sign in failed.');return} const s=await r.json();
  if(blocked.current || generation!==epoch.current)return;setSession(s);await queue('');
 }
 async function revoke(s:{csrf:string}) {
  if(revokingBusy.current)return;revokingBusy.current=true;setBusy(true);setError('');
  try { const r=await fetch('/api/reviewer/session',{method:'DELETE',headers:{'X-CSRF-Token':s.csrf}});
   if(r.status!==204 && r.status!==401)throw new Error('revocation failed');
   try {sessionStorage.removeItem(pendingKey)} catch { /* The current tab still clears its retry state. */ }
   setRevoking(null);blocked.current=false;
  } catch {setError('Sign out failed. Retry to end the session.');}
  finally {revokingBusy.current=false;setBusy(false)}
 }
 function logout() {
  if(!session || blocked.current)return;
  blocked.current=true;epoch.current++;try {sessionStorage.setItem(pendingKey,session.csrf)} catch { /* Keep the retry handle in memory. */ }
  setSession(null);setPage({items:[]});setRevoking(session);void revoke(session);
 }
 async function decide(item:Item,decision:string) {
  if(!session || blocked.current)return;const generation=epoch.current;
  const r=await fetch(`/api/reviewer/requests/${encodeURIComponent(item.id)}/decision`,{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':session.csrf},body:JSON.stringify({decision})});
  if(blocked.current || generation!==epoch.current)return;
  if(!r.ok){setError('Decision failed.');return} await queue(status);
 }
 return <main><h1>Agency reviewer</h1><p>Agency-owned synthetic demo requests</p>{error && <p role="alert">{error}</p>}{revoking ? <button disabled={busy} onClick={()=>void revoke(revoking)}>Retry sign out</button> : !session ? <form onSubmit={login}><label>Reviewer ID<input value={id} onChange={e=>setID(e.target.value)} autoComplete="username" required /></label><label>Password<input type="password" value={password} onChange={e=>setPassword(e.target.value)} autoComplete="current-password" required /></label><button>Sign in</button></form> : <><p>Signed in as {session.id}</p><button onClick={logout}>Sign out</button><h2>Requests</h2><label>Status<select value={status} onChange={e=>{setStatus(e.target.value);void queue(e.target.value)}}><option value="">All</option><option value="pending">Pending</option><option value="approved">Approved</option><option value="denied">Denied</option><option value="cancelled">Cancelled</option></select></label><ul>{page.items.map(item=><li key={item.id}><strong>{item.id}</strong> — {item.status} — account {item.account_id} — age {Math.floor(item.age_seconds / 86400)} days (received {new Date(item.created_at).toLocaleDateString()}){item.actions.map(action=><button key={action} onClick={()=>void decide(item,action)}>{action}</button>)}</li>)}</ul>{page.next_cursor && <button onClick={()=>void queue(status,page.next_cursor)}>Next page</button>}</>}</main>
}
