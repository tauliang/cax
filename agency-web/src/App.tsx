import { useEffect, useRef, useState } from 'react';
import Grants from './Grants';
import { flushSync } from 'react-dom';
import type { components } from './generated';
type Session = components['schemas']['ReviewerSession'];
type Item = components['schemas']['ReviewSummary'];
type Detail = components['schemas']['ReviewDetail'];
type Page = {items:Item[]; next_cursor?:string};
const pendingKey='reviewer-pending-logout';
function pendingLogout(): {csrf:string}|null {
 try {const csrf=sessionStorage.getItem(pendingKey);return csrf ? {csrf} : null} catch {return null}
}
export default function App() {
 const [session,setSession]=useState<Session|null>(null), [id,setID]=useState(''), [password,setPassword]=useState('');
 const [page,setPage]=useState<Page>({items:[]}), [status,setStatus]=useState(''), [error,setError]=useState('');
 const [detail,setDetail]=useState<Detail|null>(null), [notice,setNotice]=useState('');
 const [revoking,setRevoking]=useState<{csrf:string}|null>(pendingLogout), [busy,setBusy]=useState(false);
 const epoch=useRef(0), blocked=useRef(revoking!==null), revokingBusy=useRef(false);
 const detailSerial=useRef(0);
 const retries=useRef<Record<string,string>>({});
 function clearSession(message:string) {
  epoch.current++; detailSerial.current++; setSession(null); setDetail(null); setPage({items:[]}); setID(''); setPassword(''); setError(''); setNotice(message);
 }
 async function queue(filter:string,cursor='') {
  if(blocked.current)return; const generation=epoch.current; detailSerial.current++; setDetail(null);
  const p=new URLSearchParams({status:filter,cursor}); const r=await fetch(`/api/reviewer/requests?${p}`);
  if(blocked.current || generation!==epoch.current)return;
  if(r.status===401){clearSession('Your reviewer session expired. Sign in again.');return} if(!r.ok){setError('Unable to load requests.');return} const data=await r.json();
  if(!blocked.current && generation===epoch.current)setPage(data);
 }
 useEffect(()=>{if(blocked.current)return;const generation=epoch.current;fetch('/api/reviewer/session').then(r=>r.ok?r.json():null).then(s=>{if(s && !blocked.current && generation===epoch.current){setSession(s);void queue('')}}).catch(()=>{if(!blocked.current && generation===epoch.current)setError('Unable to connect.')})},[]);
 useEffect(()=>{
  const hide=(event:PageTransitionEvent)=>{if(event.persisted && !blocked.current) flushSync(()=>clearSession('Your reviewer session needs to be checked. Sign in again if it has expired.'));};
  const show=(event:PageTransitionEvent)=>{
   if(!event.persisted || blocked.current)return;
   clearSession('Checking your reviewer session after returning.');
   const generation=epoch.current;
   void fetch('/api/reviewer/session').then(r=>r.ok?r.json():null).then(s=>{
    if(blocked.current || generation!==epoch.current)return;
    if(!s){setNotice('Your reviewer session expired. Sign in again.');return}
    setSession(s);setNotice('Reviewer session restored.');void queue('');
   }).catch(()=>{if(!blocked.current && generation===epoch.current)setNotice('Unable to check your reviewer session. Sign in again.');});
  };
  window.addEventListener('pagehide',hide);window.addEventListener('pageshow',show);
  return ()=>{window.removeEventListener('pagehide',hide);window.removeEventListener('pageshow',show)};
 },[]);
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
  blocked.current=true;epoch.current++;detailSerial.current++;setDetail(null);try {sessionStorage.setItem(pendingKey,session.csrf)} catch { /* Keep the retry handle in memory. */ }
  setSession(null);setPage({items:[]});setID('');setPassword('');setNotice('');setRevoking(session);void revoke(session);
 }
 async function showDetail(item:Item) {
  if(!session || blocked.current)return; const generation=epoch.current, serial=++detailSerial.current; setDetail(null); setError('');
  try { const r=await fetch(`/api/reviewer/v2/requests/${encodeURIComponent(item.id)}`);
   if(blocked.current || generation!==epoch.current || serial!==detailSerial.current)return;
   if(r.status===401){clearSession('Your reviewer session expired. Sign in again.');return} if(!r.ok){setError('Unable to load request information.');return} const data:Detail=await r.json();
   if(blocked.current || generation!==epoch.current || serial!==detailSerial.current)return;
   if(data.id!==item.id || data.version!==item.version){setError('Request changed. Refresh the queue and try again.');return} setDetail(data);
  } catch { if(!blocked.current && generation===epoch.current && serial===detailSerial.current)setError('Unable to load request information.'); }
 }
 async function decide(item:Item,decision:string) {
  if(!session || blocked.current)return;const generation=epoch.current;
  setNotice('');
  const scope=`${item.id}:${item.version}:${decision}`; const key=retries.current[scope] ?? crypto.randomUUID(); retries.current[scope]=key;
  const r=await fetch(`/api/reviewer/v2/requests/${encodeURIComponent(item.id)}/decision`,{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':session.csrf},body:JSON.stringify({decision,expected_version:item.version,idempotency_key:key,prompt:decision==='request_information'?'confirm_synthetic_eligibility':''})});
  if(blocked.current || generation!==epoch.current)return;
  if(r.status===401){clearSession('Your reviewer session expired. Sign in again.');return} if(r.status===409){delete retries.current[scope];setError('Request changed. The current state is shown below.');await queue(status);return}
  if(!r.ok){setError('Decision failed.');return} delete retries.current[scope];setNotice('Decision recorded. The request queue has been refreshed.');await queue(status);
 }
 return <main><h1>Agency reviewer</h1><p>Agency-owned synthetic demo requests</p><p role="status" aria-live="polite">{notice}</p>{error && <p id="reviewer-error" role="alert">{error}</p>}{revoking ? <button disabled={busy} onClick={()=>void revoke(revoking)}>Retry sign out</button> : !session ? <form onSubmit={login}><label>Reviewer ID<input aria-invalid={error==='Sign in failed.' || undefined} aria-describedby={error==='Sign in failed.' ? 'reviewer-error' : undefined} value={id} onChange={e=>setID(e.target.value)} autoComplete="username" required /></label><label>Password<input type="password" aria-invalid={error==='Sign in failed.' || undefined} aria-describedby={error==='Sign in failed.' ? 'reviewer-error' : undefined} value={password} onChange={e=>setPassword(e.target.value)} autoComplete="current-password" required /></label><button>Sign in</button></form> : <><p>Signed in as {session.id}</p><button onClick={logout}>Sign out</button><Grants csrf={session.csrf} onExpired={((generation)=>()=>{if(!blocked.current && generation===epoch.current)clearSession('Your reviewer session expired. Sign in again.')})(epoch.current)}/><h2>Requests</h2><label>Status<select value={status} onChange={e=>{setStatus(e.target.value);void queue(e.target.value)}}><option value="">All</option><option value="pending">Pending</option><option value="information_required">Information required</option><option value="approved">Approved</option><option value="denied">Denied</option><option value="cancelled">Cancelled</option></select></label><ul>{page.items.map(item=><li key={item.id}><strong>{item.id}</strong> — {item.status === 'information_required' ? 'Information required' : item.status} — account {item.account_id} — age {Math.floor(item.age_seconds / 86400)} days (received {new Date(item.created_at).toLocaleDateString()}){session.roles.some(role=>role==='reviewer'||role==='agency-admin') && <button aria-label={'View information for '+item.id} onClick={()=>void showDetail(item)}>View information</button>}{detail?.id===item.id && <div><p>Request version: {detail.version}</p><p>Prompt version: {detail.prompt_version}</p><p>Prompt: {detail.prompt ? 'Confirm synthetic eligibility' : 'None'}</p><p>Answer: {detail.response === 'yes' ? 'Yes' : detail.response === 'no' ? 'No' : 'Not yet provided'}</p></div>}{item.actions.map(action=><button key={action} onClick={()=>void decide(item,action)}>{action === 'request_information' ? 'Request information' : action}</button>)}</li>)}</ul>{page.next_cursor && <button onClick={()=>void queue(status,page.next_cursor)}>Next page</button>}</>}</main>
}
