import { useEffect, useRef, useState } from 'react';
import Grants from './Grants';
import { flushSync } from 'react-dom';
import type { components } from './generated';
type Session = components['schemas']['ReviewerSession'];
type Item = components['schemas']['ReviewSummary'];
type Detail = components['schemas']['ReviewDetail'];
type Page = {items:Item[]; next_cursor?:string};
type PendingDecision = {url:string; body:string};
type SessionDeadline = {wall: number; monotonic: number; request: number};
const pendingKey='reviewer-pending-logout';
const queueLoadError = 'Unable to load requests. Retry loading requests.';
const expiredNotice = 'Your reviewer session expired. Sign in again.';
const ttlHeader = 'X-CAX-Reviewer-Session-TTL-Ms';
const maxSessionTTL = 15 * 60 * 1000;
const requestStatuses = [
 {value:'pending', label:'Pending'},
 {value:'information_required', label:'Information required'},
 {value:'approved', label:'Approved'},
 {value:'denied', label:'Denied'},
 {value:'cancelled', label:'Cancelled'},
];

function actionLabel(action: string) {
 const words = action.replaceAll('_', ' ');
 return words.charAt(0).toUpperCase() + words.slice(1);
}

function pendingLogout(): {csrf:string}|null {
 try {const csrf=sessionStorage.getItem(pendingKey);return csrf ? {csrf} : null} catch {return null}
}
export default function App() {
 const [session,setSession]=useState<Session|null>(null), [id,setID]=useState(''), [password,setPassword]=useState('');
 const [page,setPage]=useState<Page>({items:[]}), [status,setStatus]=useState(''), [error,setError]=useState('');
 const [queueLoading, setQueueLoading] = useState(false);
 const [detail,setDetail]=useState<Detail|null>(null), [notice,setNotice]=useState('');
 const [revoking,setRevoking]=useState<{csrf:string}|null>(pendingLogout), [busy,setBusy]=useState(false);
 const epoch=useRef(0), blocked=useRef(revoking!==null), revokingBusy=useRef(false);
 const sessionDeadline = useRef<SessionDeadline | null>(null);
 const requestSerial = useRef(0);
 const expiryTimer = useRef<number | undefined>(undefined);
 const queueFilter = useRef('');
 const queueSerial = useRef(0);
 const detailSerial=useRef(0), loginBusy=useRef(false), hasSession=useRef(false), activeSession=useRef<Session|null>(null);
 const [signingIn,setSigningIn]=useState(false);
 const pending=useRef<PendingDecision|null>(null), decisionBusy=useRef(false);
 const [unknownDecision,setUnknownDecision]=useState(false), [queueRetry,setQueueRetry]=useState<{filter:string;cursor:string}|null>(null);
 function clearDeadline() {
  window.clearTimeout(expiryTimer.current);
  sessionDeadline.current = null;
 }
 function clearSession(message:string) {
  clearDeadline();
  epoch.current++; detailSerial.current++; hasSession.current=false; activeSession.current=null; pending.current=null; decisionBusy.current=false; setUnknownDecision(false); setQueueRetry(null); setQueueLoading(false); setSession(null); setDetail(null); setPage({items:[]}); setID(''); setPassword(''); setError(''); setNotice(message);
 }
 function remaining(deadline: SessionDeadline) {
  return Math.min(deadline.wall - Date.now(), deadline.monotonic - performance.now());
 }
 function expireIfDue() {
  if (!sessionDeadline.current || remaining(sessionDeadline.current) > 0) return false;
  clearSession(expiredNotice);
  return true;
 }
 async function reviewerRequest(generation: number, path: RequestInfo | URL, init?: RequestInit): Promise<Response> {
  const isCurrent = () => !blocked.current && generation === epoch.current && !expireIfDue();
  if (!isCurrent()) return new Response(null, {status: 401});
  const request = ++requestSerial.current;
  const wall = Date.now();
  const monotonic = performance.now();
  const response = await fetch(path, init);
  if (!isCurrent()) return new Response(null, {status: 401});
  if (response.status === 401 || request < (sessionDeadline.current?.request ?? 0)) return response;
  const header = response.headers.get(ttlHeader);
  if (header === null && !response.ok) return response;
  const ttl = Number(header);
  if (header === null || !Number.isInteger(ttl) || ttl < 0 || ttl > maxSessionTTL) {
   clearSession('Unable to check your reviewer session. Sign in again.');
   return new Response(null, {status: 401});
  }
  const deadline = {wall: wall + ttl, monotonic: monotonic + ttl, request};
  sessionDeadline.current = deadline;
  if (expireIfDue()) return new Response(null, {status: 401});
  window.clearTimeout(expiryTimer.current);
  expiryTimer.current = window.setTimeout(expireIfDue, Math.ceil(remaining(deadline)));
  return response;
 }
 useEffect(() => {
  window.addEventListener('focus', expireIfDue);
  document.addEventListener('visibilitychange', expireIfDue);
  return () => {
   window.removeEventListener('focus', expireIfDue);
   document.removeEventListener('visibilitychange', expireIfDue);
   epoch.current++;
   clearDeadline();
  };
 }, []);
 async function queue(filter = queueFilter.current, cursor = '') {
  if (blocked.current || !activeSession.current) return;
  const generation = epoch.current;
  const binding = activeSession.current.csrf;
  const serial = ++queueSerial.current;
  const isCurrent = () => !blocked.current && generation === epoch.current && serial === queueSerial.current;
  if (filter !== queueFilter.current) {
   queueFilter.current = filter;
   setStatus(filter);
   setPage({items: []});
  }
  detailSerial.current++;
  setDetail(null);
  setQueueRetry(null);
  setQueueLoading(true);
  setError(message => message === queueLoadError ? '' : message);
  try {
   const query = new URLSearchParams({status: filter, cursor});
   const response = await reviewerRequest(generation, `/api/reviewer/requests?${query}`, {headers: {'X-CSRF-Token': binding}});
   if (!isCurrent()) return;
   if (response.status === 401) {
    clearSession(expiredNotice);
    return;
   }
   if (!response.ok) throw new Error('queue failed');
   const data: Page = await response.json();
   if (isCurrent() && !expireIfDue()) setPage(data);
  } catch {
   if (isCurrent()) {
    setError(queueLoadError);
    setQueueRetry({filter, cursor});
   }
  } finally {
   if (isCurrent()) setQueueLoading(false);
  }
 }
 useEffect(()=>{if(blocked.current)return;const generation=epoch.current;reviewerRequest(generation,'/api/reviewer/session').then(r=>r.ok?r.json():null).then(s=>{if(s && !blocked.current && generation===epoch.current && !expireIfDue()){hasSession.current=true;activeSession.current=s;setSession(s);void queue('')}}).catch(()=>{if(!blocked.current && generation===epoch.current){clearDeadline();setError('Unable to connect.')}})},[]);
 useEffect(()=>{
  const hide=(event:PageTransitionEvent)=>{if(event.persisted && !blocked.current) flushSync(()=>clearSession('Your reviewer session needs to be checked. Sign in again if it has expired.'));};
  const show=(event:PageTransitionEvent)=>{
   if(!event.persisted || blocked.current)return;
   if(loginBusy.current){clearSession('Sign-in was interrupted. Try again after it finishes.');return}
   clearSession('Checking your reviewer session after returning.');
   const generation=epoch.current;
   void reviewerRequest(generation,'/api/reviewer/session').then(r=>r.ok?r.json():null).then(s=>{
    if(blocked.current || generation!==epoch.current || expireIfDue())return;
    if(!s){setNotice(expiredNotice);return}
    hasSession.current=true;activeSession.current=s;setSession(s);setNotice('Reviewer session restored.');void queue('');
   }).catch(()=>{if(!blocked.current && generation===epoch.current){clearDeadline();setNotice('Unable to check your reviewer session. Sign in again.');}});
  };
  window.addEventListener('pagehide',hide);window.addEventListener('pageshow',show);
  return ()=>{window.removeEventListener('pagehide',hide);window.removeEventListener('pageshow',show)};
 },[]);
 async function login(e:React.FormEvent) {
  e.preventDefault();if(blocked.current || loginBusy.current || hasSession.current)return;loginBusy.current=true;setSigningIn(true);const generation=++epoch.current;setError('');
  try {
   const r=await reviewerRequest(generation,'/api/reviewer/session',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id,password})});
   if(blocked.current || generation!==epoch.current)return;
   if(!r.ok)throw new Error('login failed'); const s=await r.json();
   if(blocked.current || generation!==epoch.current || expireIfDue())return;setPassword('');hasSession.current=true;activeSession.current=s;setSession(s);void queue('');
  } catch {if(!blocked.current && generation===epoch.current){clearDeadline();setPassword('');setError('Sign in failed. Check your credentials or connection, then try again.')}}
  finally {loginBusy.current=false;setSigningIn(false)}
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
  clearDeadline();
  blocked.current=true;epoch.current++;detailSerial.current++;hasSession.current=false;activeSession.current=null;pending.current=null;decisionBusy.current=false;setUnknownDecision(false);setQueueRetry(null);setDetail(null);try {sessionStorage.setItem(pendingKey,session.csrf)} catch { /* Keep the retry handle in memory. */ }
  setSession(null);setPage({items:[]});setID('');setPassword('');setNotice('');setRevoking(session);void revoke(session);
 }
 async function showDetail(item:Item) {
  if(!session || blocked.current)return; const generation=epoch.current, serial=++detailSerial.current; setDetail(null); setError('');
  try { const r=await reviewerRequest(generation,`/api/reviewer/v2/requests/${encodeURIComponent(item.id)}`,{headers:{'X-CSRF-Token':session.csrf}});
   if(blocked.current || generation!==epoch.current || serial!==detailSerial.current)return;
   if(r.status===401){clearSession(expiredNotice);return} if(!r.ok){setError('Unable to load request information.');return} const data:Detail=await r.json();
   if(blocked.current || generation!==epoch.current || serial!==detailSerial.current || expireIfDue())return;
   if(data.id!==item.id || data.version!==item.version){setError('Request changed. Refresh the queue and try again.');return} setDetail(data);
  } catch { if(!blocked.current && generation===epoch.current && serial===detailSerial.current)setError('Unable to load request information.'); }
 }
 async function sendDecision(request:PendingDecision) {
  if(!session || blocked.current || decisionBusy.current)return; const generation=epoch.current; decisionBusy.current=true;setNotice('');setError('');
  try {
   const r=await reviewerRequest(generation,request.url,{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':session.csrf},body:request.body});
   if(blocked.current || generation!==epoch.current)return;
   if(r.status===401){clearSession(expiredNotice);return}
   if(r.status===409){await r.json();if(blocked.current || generation!==epoch.current || expireIfDue())return;pending.current=null;setUnknownDecision(false);setError('Request changed. The current state is shown below.');await queue();return}
   if(r.status>=500)throw new Error('unknown outcome');
   if(!r.ok){pending.current=null;setUnknownDecision(false);setError('Decision failed.');return}
   if(r.status!==204)await r.json();
   if(blocked.current || generation!==epoch.current || expireIfDue())return;
   pending.current=null;setUnknownDecision(false);setNotice('Decision recorded. The request queue has been refreshed.');await queue();
  } catch {if(!blocked.current && generation===epoch.current){setUnknownDecision(true);setError('The decision outcome is unknown. Retry decision to safely check its result.')}}
  finally {if(generation===epoch.current)decisionBusy.current=false}
 }
 async function decide(item:Item,decision:string) {
  if(!session || blocked.current || pending.current || decisionBusy.current)return;
  const request={url:`/api/reviewer/v2/requests/${encodeURIComponent(item.id)}/decision`,body:JSON.stringify({decision,expected_version:item.version,idempotency_key:crypto.randomUUID(),prompt:decision==='request_information'?'confirm_synthetic_eligibility':''})};
  pending.current=request;await sendDecision(request);
 }
 const renderedGeneration = epoch.current;
 const signInError = error.startsWith('Sign in failed.');
 const canViewInformation = session?.roles.some(role => role === 'reviewer' || role === 'agency-admin');

 return <>
  <a className="skip-link" href="#reviewer-main">Skip to main content</a>
  <header className="reviewer-header">
   <div className="reviewer-header-inner">
    <div>
     <p className="reviewer-context">CAX sandbox demo</p>
     <h1>Agency reviewer</h1>
    </div>
    {session && <div className="reviewer-session">
     <p>Signed in as {session.id}</p>
     <button type="button" onClick={logout}>Sign out</button>
    </div>}
   </div>
  </header>
  <main id="reviewer-main">
   <p className="reviewer-notice" role="status" aria-live="polite">{notice}</p>
   {(error || (session && (queueRetry || unknownDecision))) && <div className="reviewer-error">
    {error && <p id="reviewer-error" role="alert">{error}</p>}
    {queueRetry && session && <button type="button" onClick={() => void queue(queueRetry.filter, queueRetry.cursor)}>Retry loading requests</button>}
    {unknownDecision && session && <button type="button" onClick={() => { if (pending.current) void sendDecision(pending.current); }}>Retry decision</button>}
   </div>}
   {revoking ? <button type="button" disabled={busy} onClick={() => void revoke(revoking)}>Retry sign out</button> : !session ? (
    <section className="reviewer-login" aria-labelledby="reviewer-login">
     <h2 id="reviewer-login">Sign in</h2>
     <p>Use your reviewer account for this simulated agency.</p>
     <form onSubmit={login}>
      <label>
       Reviewer ID
       <input aria-invalid={signInError || undefined} aria-describedby={signInError ? 'reviewer-error' : undefined}
        value={id} onChange={event => setID(event.target.value)} autoComplete="username" required />
      </label>
      <label>
       Password
       <input type="password" aria-invalid={signInError || undefined} aria-describedby={signInError ? 'reviewer-error' : undefined}
        value={password} onChange={event => setPassword(event.target.value)} autoComplete="current-password" required />
      </label>
      <button className="primary" disabled={signingIn}>Sign in</button>
     </form>
    </section>
   ) : <>
    <section className="reviewer-section" aria-labelledby="request-queue-heading" aria-busy={queueLoading}>
     <div className="queue-heading">
      <h2 id="request-queue-heading">Requests</h2>
      <label className="queue-filter">Status
       <select value={status} onChange={event => void queue(event.target.value)}>
        <option value="">All</option>
        {requestStatuses.map(item => <option key={item.value} value={item.value}>{item.label}</option>)}
       </select>
      </label>
     </div>
     {queueLoading && <p className="queue-empty">Loading requests…</p>}
     {!queueLoading && !queueRetry && page.items.length === 0 && <p className="queue-empty">No requests match this filter.</p>}
     {page.items.length > 0 && <ul className="queue-list" role="list">
      {page.items.map(item => (
       <li key={item.id}>
        <article className="queue-card" aria-label={'Request ' + item.id}>
         <div className="queue-card-heading">
          <h3>{item.id}</h3>
          <span className={'badge ' + (item.status === 'approved' ? 'ready' : item.status === 'pending' || item.status === 'cancelled' ? 'progress' : 'attention')}>
           {requestStatuses.find(status => status.value === item.status)?.label ?? actionLabel(item.status)}
          </span>
         </div>
         <dl className="request-summary">
          <div><dt>Agency account</dt><dd>{item.account_id}</dd></div>
          <div><dt>Received</dt><dd>{new Date(item.created_at).toLocaleDateString()}</dd></div>
          <div><dt>Days since received</dt><dd>{Math.floor(item.age_seconds / 86400)}</dd></div>
         </dl>
         {(canViewInformation || item.actions.length > 0) && (
          <div className="request-actions" role="group" aria-label={'Actions for ' + item.id}>
           {canViewInformation && <button type="button" aria-label={'View information for ' + item.id} onClick={() => void showDetail(item)}>View information</button>}
           {item.actions.map(action => (
            <button type="button" key={action} className={action === 'approve' ? 'primary' : undefined}
             disabled={unknownDecision} onClick={() => void decide(item, action)}>{actionLabel(action)}</button>
           ))}
          </div>
         )}
         {detail?.id === item.id && <div className="request-details">
          <p>Request version: {detail.version}</p>
          <p>Prompt version: {detail.prompt_version}</p>
          <p>Prompt: {detail.prompt ? 'Confirm synthetic eligibility' : 'None'}</p>
          <p>Answer: {detail.response === 'yes' ? 'Yes' : detail.response === 'no' ? 'No' : 'Not yet provided'}</p>
         </div>}
        </article>
       </li>
      ))}
     </ul>}
     {page.next_cursor && <button type="button" onClick={() => void queue(status, page.next_cursor)}>Next page</button>}
    </section>
    <Grants csrf={session.csrf} request={(path, init) => reviewerRequest(renderedGeneration, path, init)}
     onExpired={() => { if (!blocked.current && renderedGeneration === epoch.current) clearSession(expiredNotice); }} />
   </>}
  </main>
 </>;
}
