import {useEffect,useRef,useState} from 'react';
import type {components} from './generated';
type Grant=components['schemas']['ReviewedGrant'];
export default function Grants({csrf,request:send,onExpired=()=>{}}:{csrf:string;request:typeof fetch;onExpired?:()=>void}) {
 const [items,setItems]=useState<Grant[]>([]),[cursor,setCursor]=useState(''),[error,setError]=useState(''),[notice,setNotice]=useState('');
 const alive=useRef(true),serial=useRef(0),keys=useRef<Record<string,string>>({});
 useEffect(()=>{alive.current=true;return()=>{alive.current=false;serial.current++}},[]);
 async function load(after=''){
  const request=++serial.current;
  try {const r=await send(`/api/reviewer/v2/grants?cursor=${encodeURIComponent(after)}`,{headers:{'X-CSRF-Token':csrf}});if(!alive.current || request!==serial.current)return;if(r.status===401){onExpired();return}if(!r.ok)throw new Error();const page=await r.json();if(alive.current && request===serial.current){setItems(page.items);setCursor(page.next_cursor)}}
  catch {if(alive.current && request===serial.current)setError('Unable to load grants. Retry.');}
 }
 async function decide(g:Grant,decision:string){
  const scope=`${g.account_id}:${g.version}:${decision}`, key=keys.current[scope]??crypto.randomUUID();keys.current[scope]=key;setError('');setNotice('');
  try{const r=await send(`/api/reviewer/v2/grants/${encodeURIComponent(g.account_id)}/decision`,{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':csrf},body:JSON.stringify({decision,expected_version:g.version,idempotency_key:key})});
   if(!alive.current)return;if(r.status===401){onExpired();return}if(r.status===409){delete keys.current[scope];setError('Grant changed. Current state is shown below.');await load();return}if(!r.ok)throw new Error();delete keys.current[scope];setNotice('Grant decision recorded. Refreshing the list.');await load();
  }catch{if(alive.current)setError('Decision failed. Retry uses the same decision key.');}
 }
 return <section className="reviewer-section" aria-label="Grants and access reviews"><h2>Grants and access reviews</h2><p>Agency demo policy: approvals last 24 hours by default. Keep and resume preserve the expiry. Extension requires a new approved request.</p><button onClick={()=>void load()}>Load grants and reviews</button><p role="status" aria-live="polite">{notice}</p>{error && <p role="alert">{error}</p>}<ul className="queue-list" role="list">{items.map(g=><li className="queue-card" key={g.account_id}><strong>{g.account_id}</strong><p>Grant: {g.state} — version {g.version}</p><p>Starts (UTC): {g.starts_at}</p><p>Expires (UTC): {g.expires_at}</p>{g.review_state && <p>Review: {g.review_state}</p>}{g.actions.map(action=><button key={action} onClick={()=>void decide(g,action)}>{action}</button>)}</li>)}</ul>{cursor && <button onClick={()=>void load(cursor)}>Next grants</button>}</section>
}
