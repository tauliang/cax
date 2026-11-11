import { useEffect, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import type { components } from './api/generated';
import { api, APIError, type Fetcher } from './api/client';
import { approvedInformationURL, approvedLaunchURL, describeStatus, explainStatus, formatTime, type Group } from './display';
import Confirmation from './Confirmation';
import Verification from './Verification';
import caxLogo from './assets/cax-logo.svg';

type S = components['schemas'];
type OperationProtocol = {intent:'new'|'retry';generation:number};
const groups: [Group, string][] = [['attention', 'Needs attention'], ['progress', 'In progress'], ['ready', 'Ready to use']];
const sessionEnded = 'Your session ended. Sign in again and choose your services.';
const refreshFailed = 'Could not refresh service statuses. Try again to get the latest information.';
const toggle = (items: string[], id: string) => items.includes(id) ? items.filter(item => item !== id) : [...items, id];

const actionLabels: Record<S['ActionRequirement']['action'], string> = {
  view_status: 'Check status',
  request_access: 'Request access',
  cancel_request: 'Cancel a request',
  launch: 'Open service',
  information_handoff: 'Respond to an agency request',
};

const loginGovRequirement: Record<S['ActionRequirement']['assurance_hint'], string> = {
  auth_only_sufficient: 'Login.gov basic sign-in meets this requirement.',
  stronger_required: 'This action requires stronger verification.',
  unknown: 'Login.gov compatibility is unknown.',
};

function LoginGovRequirements({ service }: { service: S['Service'] }) {
  const requirements = service.action_requirements;
  if (!requirements?.length) {
    const hint = service.assurance_hint ?? 'unknown';
    const copy = hint === 'stronger_required'
      ? 'This service requires stronger verification.'
      : loginGovRequirement[hint];
    return <p className="quiet">{copy}</p>;
  }
  return <details>
    <summary>Login.gov requirements by action</summary>
    <ul>
      {requirements.map(requirement => <li key={requirement.action}>
        {actionLabels[requirement.action]}: {loginGovRequirement[requirement.assurance_hint]}
      </li>)}
    </ul>
    <p>Each agency decides access based on its own rules.</p>
  </details>;
}

export default function App({ fetcher = fetch }: { fetcher?: Fetcher }) {
  const [verification,setVerification]=useState<S['VerificationState']>({state:'none'});
  const [catalog, setCatalog] = useState<S['Catalog'] | null>(null);
  const providerLabel = catalog?.authentication_provider === 'synthetic' ? 'Local stronger assurance simulation' : catalog?.authentication_provider === 'logingov' ? 'Login.gov sandbox' : 'ID.me sandbox';
  const [catalogError, setCatalogError] = useState(false);
  const [session, setSession] = useState<S['Session'] | null>(null);
  const [checkingSession, setCheckingSession] = useState(true);
  const [loginArrival] = useState(() => {
    const url = new URL(window.location.href);
    const error = url.searchParams.get('auth_error');
    return {
      dashboard: url.pathname === '/my-services' && !url.search && !url.hash,
      recovery: error === null ? null : error === 'cancelled'
        ? 'Sign-in was cancelled. You can try again or keep exploring services.'
        : 'Sign-in could not be completed. Try again when you are ready.',
    };
  });
  const loginArrivalHandled = useRef(false);
  const loginRecovery = useRef<HTMLParagraphElement>(null);
  const dashboardHeading = useRef<HTMLHeadingElement>(null);
  const expiredSessionAlert = useRef<HTMLParagraphElement>(null);
  const loginGov = catalog?.authentication_provider === 'logingov';
  const [selected, setSelected] = useState<string[]>([]);
  const [recommendations, setRecommendations] = useState<Record<string, string[]>>({});
  const [activeBundles, setActiveBundles] = useState<Record<string, string[]>>({});
  const manualSelections = useRef(new Set<string>());
  const selectionRevision = useRef(0);
  const localWithdrawals = useRef(new Map<string,boolean>());
  const serviceVersions = useRef(new Map<string, number>());
  const [withdrawals, setWithdrawals] = useState<string[]>([]);
  const [connected, setConnected] = useState<string[]>([]);
  const connectedRef = useRef<string[]>([]);
  const [statuses, setStatuses] = useState<S['ServiceStatus'][]>([]);
  const [statusVersion, setStatusVersion] = useState(0);
  const idleDeadline = useRef(0);
  const [activityVersion, setActivityVersion] = useState(0);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [busy, setBusy] = useState<string[]>([]);
  const running = useRef(new Set<string>());
  const epoch = useRef(0);
  const sessionScope = useRef<string | null>(null);
  const [masked, setMasked] = useState(false);
  const [list, setList] = useState(false);
  const [filter, setFilter] = useState('all');
  const logoutToken = useRef<string | null>(null);
  const [logoutUnconfirmed, setLogoutUnconfirmed] = useState(false);
  const [requests, setRequests] = useState<Record<string, S['AccessRequest']>>({});
  const [versionedRequests, setVersionedRequests] = useState<Record<string, S['AccessRequestV2']>>({});
  const cancellationKeys = useRef(new Map<string,{version:number; key:string; operation:OperationProtocol; rejected?:boolean}>());
  const [unknownRequests, setUnknownRequests] = useState<string[]>([]);
  const requestKeys = useRef(new Map<string, string>());
  const requestProtocols = useRef(new Map<string,OperationProtocol>());
  const [confirmation, setConfirmation] = useState<{ service: S['Service']; action: 'request_access' | 'launch' } | null>(null);

  function resetSessionRefs() {
    setVerification({state:'none'});
    connectedRef.current = []; manualSelections.current.clear(); selectionRevision.current = 0;
    localWithdrawals.current.clear(); serviceVersions.current.clear(); cancellationKeys.current.clear();
    requestKeys.current.clear(); requestProtocols.current.clear(); running.current.clear(); setBusy([]);
    idleDeadline.current = 0; setMasked(false); setList(false); setFilter('all');
    setRequests({}); setVersionedRequests({}); setUnknownRequests([]); setWithdrawals([]); setConfirmation(null);
  }
  function bindSession(value: S['Session']) {
    if (!value.csrf_token) throw new Error('Missing session token');
    if (sessionScope.current !== value.csrf_token) resetSessionRefs();
    sessionScope.current = value.csrf_token;
  }
  function clearPrivate(message: string) {
    epoch.current++;
    resetSessionRefs(); sessionScope.current = null;
    setSession(null); setConnected([]); setStatuses([]); setSelected([]);
    setRecommendations({}); setActiveBundles({}); setNotice(''); setError(message);
    setRequests({}); setVersionedRequests({}); cancellationKeys.current.clear(); setUnknownRequests([]); requestKeys.current.clear(); requestProtocols.current.clear(); localWithdrawals.current.clear(); setConfirmation(null);
    setWithdrawals([]); manualSelections.current.clear(); selectionRevision.current = 0; serviceVersions.current.clear();
    setMasked(false); setList(false); setFilter('all');
    idleDeadline.current = 0;
  }
  function rememberServerActivity() {
    idleDeadline.current = Date.now() + 15 * 60 * 1000;
    setActivityVersion(value => value + 1);
  }
  async function loadCatalog() {
    setCatalogError(false);
    try { setCatalog(await api<S['Catalog']>(fetcher, '/api/catalog')); }
    catch { setCatalogError(true); }
  }
  useEffect(() => {
    let live = true; const captured=epoch.current;
    void loadCatalog();
    void api<S['Session']>(fetcher, '/api/session').then(async value => { if (live && captured===epoch.current) { if (value.authenticated) { bindSession(value); rememberServerActivity(); setSession(value); if(value.verification_pending){ const v=await api<S['VerificationState']>(fetcher,'/api/v2/verifications'); if(!live||captured!==epoch.current)return; setVerification(v);if((v.state==='recovery_required'||v.state==='expired'))return;} const choices=await api<S['SelectionState']>(fetcher,'/api/selections'); if (!live || captured!==epoch.current) return; installSelections(choices,true); if(choices.connected_service_ids.length) await refresh(captured); } else setSession(null); } }).catch(() => { if (live && captured===epoch.current) setError('Sign-in is temporarily unavailable. You can still explore the public catalog.'); }).finally(() => { if (live && captured===epoch.current) setCheckingSession(false); });
    return () => { live = false; epoch.current++; };
  }, [fetcher]);
  useEffect(() => {
    if (!loginGov || checkingSession || loginArrivalHandled.current) return;
    loginArrivalHandled.current = true;
    if (loginArrival.recovery) {
      const url = new URL(window.location.href);
      url.searchParams.delete('auth_error');
      window.history.replaceState(window.history.state, '', url);
    }
    if (document.activeElement !== document.body) return;
    if (loginArrival.recovery) loginRecovery.current?.focus();
    else if (loginArrival.dashboard && session?.authenticated) dashboardHeading.current?.focus();
  }, [checkingSession, loginArrival, loginGov, session?.authenticated]);
  useEffect(() => {
    if (error === sessionEnded && document.activeElement === document.body) {
      expiredSessionAlert.current?.focus();
    }
  }, [error]);
  useEffect(() => {
    if (!session) return;
    const deadline = Math.min(Date.parse(session.expires_at), idleDeadline.current);
    const timer = window.setTimeout(() => clearPrivate(sessionEnded), Math.max(0, deadline - Date.now()));
    return () => window.clearTimeout(timer);
  }, [session, activityVersion]);
  useEffect(() => {
    const now = Date.now();
    const next = Math.min(...statuses.map(status => Date.parse(status.valid_until)).filter(deadline => deadline > now));
    if (!Number.isFinite(next)) return;
    const timer = window.setTimeout(() => {
      setStatusVersion(value => value + 1);
      setNotice('One or more service statuses expired. Refresh statuses before starting another transaction.');
    }, next - now);
    return () => window.clearTimeout(timer);
  }, [statuses, statusVersion]);
  useEffect(() => {
    function hide(event: PageTransitionEvent) {
      if (!event.persisted) return;
      epoch.current++;
      flushSync(() => { setSession(null); setConnected([]); setStatuses([]); setSelected([]); setRecommendations({}); setActiveBundles({}); setRequests({}); setVersionedRequests({}); setUnknownRequests([]); setWithdrawals([]); setConfirmation(null); setVerification({state:'none'}); setNotice(''); setError(''); setCheckingSession(true); });
    }
    function restored(event: PageTransitionEvent) {
      if (!event.persisted || logoutToken.current) return;
      const generation=++epoch.current;
      setCheckingSession(true); setSession(null); setConnected([]); setStatuses([]); setRequests({}); setVersionedRequests({}); setNotice('');
      void api<S['Session']>(fetcher, '/api/session').then(async value => {
        if (generation!==epoch.current) return;
        if (!value.authenticated) { clearPrivate(sessionEnded); setCheckingSession(false); return; }
        bindSession(value);
        if(value.verification_pending){const v=await api<S['VerificationState']>(fetcher,'/api/v2/verifications');if(generation!==epoch.current)return;setVerification(v);if((v.state==='recovery_required'||v.state==='expired')){setSession(value);return;}}
        const choices=await api<S['SelectionState']>(fetcher,'/api/selections');
        if (generation!==epoch.current) return;
        rememberServerActivity(); setSession(value); installSelections(choices,true);
        if (connectedRef.current.length) await refresh(generation);
      }).catch(() => { if(generation===epoch.current) { clearPrivate('Unable to check your session. Sign in again.'); setCheckingSession(false); } }).finally(() => { if(generation===epoch.current) setCheckingSession(false); });
    }
    window.addEventListener('pagehide', hide); window.addEventListener('pageshow', restored);
    return () => { window.removeEventListener('pagehide', hide); window.removeEventListener('pageshow', restored); };
  }, []);

  async function run(key: string, action: (generation: number) => Promise<void>) {
    if (running.current.has(key)) return;
    if (!session || !(Math.min(Date.parse(session.expires_at), idleDeadline.current) > Date.now())) { clearPrivate(sessionEnded); return; }
    rememberServerActivity();
    running.current.add(key); setBusy([...running.current]); setError('');
    const generation = epoch.current, scope = sessionScope.current;
    try { await action(generation); }
    catch (cause) {
      if (generation !== epoch.current) return;
      if(cause instanceof APIError && cause.verificationHandle){setVerification({state:'offered',handle:cause.verificationHandle});setError('');}
      else if (cause instanceof APIError && cause.status === 401) clearPrivate(sessionEnded);
      else if (key === 'refresh') setError(refreshFailed);
      else setError('This operation could not be completed. Try again or contact the agency.');
    } finally { if (scope===sessionScope.current) { running.current.delete(key); setBusy([...running.current]); } }
  }
  async function signOut() {
    if (running.current.has('logout')) return;
    logoutToken.current = logoutToken.current ?? session!.csrf_token;
    clearPrivate('');
    running.current.add('logout'); setBusy([...running.current]); setLogoutUnconfirmed(true);
    setNotice('Signing out. Private details have been cleared from this page.');
    try {
      await api(fetcher, '/api/logout', { method: 'POST', csrf: logoutToken.current });
      logoutToken.current = null; setLogoutUnconfirmed(false);
      setNotice('Signed out locally. Sign in again to choose your services.');
    } catch (cause) {
      if (cause instanceof APIError && cause.status === 401) {
        logoutToken.current = null; setLogoutUnconfirmed(false); setNotice('Your local session has ended.');
      } else setError('Sign-out could not be confirmed. Private details are hidden. Retry sign-out to invalidate the server session.');
    } finally { running.current.delete('logout'); setBusy([...running.current]); }
  }
  async function refresh(generation: number) {
    const versions = new Map(connectedRef.current.map(id => [id, serviceVersions.current.get(id)]));
    const result = await api<S['Dashboard']>(fetcher, '/api/my-services');
    if (generation !== epoch.current) return;
    setStatuses(previous => connectedRef.current.flatMap(id => {
      if (versions.get(id) !== serviceVersions.current.get(id)) return previous.filter(item => item.service_id === id);
      const returned = result.statuses.find(item => item.service_id === id);
      return [returned ?? { service_id: id, state: 'unavailable', effect: 'indeterminate', allowed_actions: [], reason_code: 'status_not_returned', policy_version: '', decision_ref: '', checked_at: '', valid_until: '' }];
    }));
    setNotice('Service statuses updated. Each agency remains responsible for its decision.');
  }
  function installSelections(value: S['SelectionState'], restoreDrafts = false) {
    if(value.revision<selectionRevision.current)return;
    selectionRevision.current=value.revision;
    for(const [id,acknowledged] of localWithdrawals.current){if(acknowledged && !value.connected_service_ids.includes(id) && !value.pending_withdrawals.includes(id))localWithdrawals.current.delete(id);}
    const masked=new Set(localWithdrawals.current.keys());
    value={...value,connected_service_ids:value.connected_service_ids.filter(id=>!masked.has(id)),manual_service_ids:value.manual_service_ids.filter(id=>!masked.has(id)),bundles:Object.fromEntries(Object.entries(value.bundles).map(([owner,ids])=>[owner,ids.filter(id=>!masked.has(id))])),pending_withdrawals:[...new Set([...value.pending_withdrawals,...masked])],pending_request_services:value.pending_request_services.filter(id=>!masked.has(id))};
    const removed=connectedRef.current.filter(id=>!value.connected_service_ids.includes(id));
    for(const id of [...removed,...value.connected_service_ids.filter(id=>!connectedRef.current.includes(id))]) serviceVersions.current.set(id,(serviceVersions.current.get(id)??0)+1);
    manualSelections.current=new Set(value.manual_service_ids);
    setActiveBundles(value.bundles); if(restoreDrafts) setRecommendations(value.bundles);
    connectedRef.current=value.connected_service_ids;setConnected(value.connected_service_ids);
    setSelected([...new Set([...value.manual_service_ids,...Object.values(value.bundles).flat()])].filter(id=>!value.connected_service_ids.includes(id)&&!value.pending_withdrawals.includes(id)));
    setWithdrawals(value.pending_withdrawals);
    setStatuses(items=>items.filter(item=>value.connected_service_ids.includes(item.service_id)));
    setRequests(items=>Object.fromEntries(Object.entries(items).filter(([id])=>!removed.includes(id))));
    setVersionedRequests(items=>Object.fromEntries(Object.entries(items).filter(([id])=>!removed.includes(id))));
    for(const id of removed){requestKeys.current.delete(id);requestProtocols.current.delete(id);for(const key of cancellationKeys.current.keys())if(key.startsWith(id+'/'))cancellationKeys.current.delete(key);}
    setUnknownRequests(items=>[...new Set([...items.filter(id=>!removed.includes(id)),...value.pending_request_services])]);
    setConfirmation(current=>current && removed.includes(current.service.id)?null:current);
  }
  async function recoverSelections(generation: number) {
    const value=await api<S['SelectionState']>(fetcher,'/api/selections');
    if(generation===epoch.current)installSelections(value);
  }
  async function saveSelections(generation:number,bundles:Record<string,string[]>,manual:string[]) {
    try {
      const value=await api<S['SelectionState']>(fetcher,'/api/selections',{method:'PUT',csrf:session!.csrf_token,body:{expected_revision:selectionRevision.current,bundles,manual_service_ids:manual} satisfies S['SelectionInput']});
      if(generation===epoch.current)installSelections(value);
    } catch(cause) { if(generation===epoch.current)await recoverSelections(generation);throw cause; }
  }
  function selectManual(id:string) {
    const manual=toggle([...manualSelections.current],id);
    if(!session){manualSelections.current=new Set(manual);setSelected(manual);return;}
    manualSelections.current=new Set(manual);
    setSelected([...new Set([...manual,...Object.values(activeBundles).flat()])].filter(service=>!connectedRef.current.includes(service)&&!withdrawals.includes(service)));
    void run('selection',generation=>saveSelections(generation,activeBundles,manual));
  }
  function grant() {
    void run('consent', async generation => {
      const ids=selected.filter(id=>!connectedRef.current.includes(id));
      try {
        await saveSelections(generation,activeBundles,[...manualSelections.current]);
        if(generation!==epoch.current)return;
        await api<S['Consent']>(fetcher,'/api/consents',{method:'POST',csrf:session!.csrf_token,body:{service_ids:ids,purpose:'status'} satisfies S['ConsentInput']});
      } finally {if(generation===epoch.current)await recoverSelections(generation);}
      if(generation===epoch.current)await refresh(generation);
    });
  }
  function applyBundle(bundleID:string,ids:string[],deactivate=false) {
    const next={...activeBundles};if(deactivate)delete next[bundleID];else next[bundleID]=[...ids];
    void run('selection',async generation=>{
      await saveSelections(generation,next,[...manualSelections.current]);
      if(generation!==epoch.current)return;
      if(deactivate)setRecommendations(items=>({...items,[bundleID]:[]}));
      setNotice(deactivate?'Bundle deactivated. Independent and shared connections remain usable. Agency records are not cancelled.':'Recommendations selected. Review status permission before connecting.');
    });
  }
  function withdraw(id: string) {
    void run('withdraw/' + id, async generation => {
      localWithdrawals.current.set(id,false);
      manualSelections.current.delete(id);
      serviceVersions.current.set(id, (serviceVersions.current.get(id) ?? 0) + 1);
      setWithdrawals(items => [...new Set([...items, id])]);
      connectedRef.current = connectedRef.current.filter(value => value !== id);
      setConnected(connectedRef.current); setStatuses(items => items.filter(item => item.service_id !== id));
      setSelected(items => items.filter(value => value !== id));
      setRequests(items => Object.fromEntries(Object.entries(items).filter(([key]) => key !== id)));
      setVersionedRequests(items => Object.fromEntries(Object.entries(items).filter(([key]) => key !== id)));
      for (const key of cancellationKeys.current.keys()) if (key.startsWith(id + "/")) cancellationKeys.current.delete(key);
      requestKeys.current.delete(id);requestProtocols.current.delete(id); setUnknownRequests(items => items.filter(value => value !== id));
      await api(fetcher, '/api/consents/' + encodeURIComponent(id), { method: 'DELETE', csrf: session!.csrf_token });
      if (generation === epoch.current) {
        localWithdrawals.current.set(id,true);
        await recoverSelections(generation);
        setNotice('Service disconnected. Status permission has been withdrawn.');
      }
    });
  }
  function submitRequest(service: S['Service'], fresh = false) {
    void run('request/' + service.id, async generation => {
      const version = serviceVersions.current.get(service.id);
      if (fresh && ((versionedRequests[service.id] && !['pending','information_required'].includes(versionedRequests[service.id].state)) || (requests[service.id] && requests[service.id].state !== 'pending'))) {
        requestKeys.current.delete(service.id);requestProtocols.current.delete(service.id);
        setRequests(items => Object.fromEntries(Object.entries(items).filter(([id]) => id !== service.id)));
        setVersionedRequests(items => Object.fromEntries(Object.entries(items).filter(([id]) => id !== service.id)));
      }
      let protocol=requestProtocols.current.get(service.id);
      if(!protocol){
        const snapshot=await api<S['SelectionState']>(fetcher,'/api/selections');
        if(generation!==epoch.current || !connectedRef.current.includes(service.id) || serviceVersions.current.get(service.id)!==version)return;
        protocol={intent:fresh?'new':'retry',generation:snapshot.request_generations?.[service.id]??0};requestProtocols.current.set(service.id,protocol);
      }
      const key = requestKeys.current.get(service.id) ?? crypto.randomUUID();
      requestKeys.current.set(service.id, key);
      try {
        const value = await api<S['AccessRequest']>(fetcher, '/api/services/' + encodeURIComponent(service.id) + '/requests', { method: 'POST', csrf: session!.csrf_token, key, operation:protocol, body: { confirmed: true, purpose: 'request_access' } satisfies S['TransactionInput'] });
        if (generation !== epoch.current || !connectedRef.current.includes(service.id) || serviceVersions.current.get(service.id) !== version) return;
        setRequests(items => ({ ...items, [service.id]: value }));
        setUnknownRequests(items => items.filter(id => id !== service.id));
        setNotice('Agency request ' + value.state + '. Check manually for the next decision.');
      } catch (cause) {
        if (cause instanceof APIError && (cause.status === 401 || cause.verificationHandle)) throw cause;
        if (generation !== epoch.current || !connectedRef.current.includes(service.id) || serviceVersions.current.get(service.id) !== version) return;
        setUnknownRequests(items => [...new Set([...items, service.id])]);
        setError('The request outcome is unknown. Check statuses or retry the same request safely; no new logical request will be created.');
      }
    });
  }
  async function cancellationProtocol(service:string,request:string,fresh=false):Promise<OperationProtocol>{
    const snapshot=await api<S['SelectionState']>(fetcher,'/api/selections');
    return {intent:!fresh && snapshot.cancellation_requests?.[service]===request?'retry':'new',generation:snapshot.cancellation_generations?.[service]??0};
  }
  function checkRequest(service: S['Service'], id: string, cancel = false) {
    void run('request/' + service.id, async generation => {
      const version = serviceVersions.current.get(service.id);
      if (service.allowed_actions.includes('information_handoff')) {
        const path = '/api/v2/services/' + encodeURIComponent(service.id) + '/requests/' + encodeURIComponent(id);
        const previous = cancel ? cancellationKeys.current.get(service.id + '/' + id) : undefined;
        const retry = previous?.rejected ? undefined : previous;
        let value = retry ? versionedRequests[service.id] : await api<S['AccessRequestV2']>(fetcher, path);
        if (generation !== epoch.current || !connectedRef.current.includes(service.id) || serviceVersions.current.get(service.id) !== version) return;
        if (cancel) {
          const attempt = retry ?? {version:value!.version,key:crypto.randomUUID(),operation:await cancellationProtocol(service.id,id,previous?.rejected)};
          if(generation!==epoch.current || !connectedRef.current.includes(service.id) || serviceVersions.current.get(service.id)!==version)return;
          cancellationKeys.current.set(service.id + '/' + id,attempt);
          try { value = await api<S['AccessRequestV2']>(fetcher,path,{method:'DELETE',csrf:session!.csrf_token,key:attempt.key,operation:attempt.operation,body:{expected_version:attempt.version}}); }
          catch (cause) {
            if (cause instanceof APIError && cause.status === 409) {
              const current=await api<S['AccessRequestV2']>(fetcher,path);
              if (generation===epoch.current && connectedRef.current.includes(service.id) && serviceVersions.current.get(service.id)===version) {
                cancellationKeys.current.set(service.id+'/'+id,{...attempt,rejected:true});
                setVersionedRequests(items=>({...items,[service.id]:current}));
              }
            }
            throw cause;
          }
          cancellationKeys.current.delete(service.id + '/' + id);
        }
        if (generation !== epoch.current || !connectedRef.current.includes(service.id) || serviceVersions.current.get(service.id) !== version) return;
        if (!value) throw new Error('Request state unavailable');
        setVersionedRequests(items => ({...items,[service.id]:value})); setNotice('Agency request ' + value.state.replace('_',' ') + '.'); return;
      }
      let attempt=cancellationKeys.current.get(service.id+'/'+id);
      if(cancel && !attempt){attempt={version:0,key:crypto.randomUUID(),operation:await cancellationProtocol(service.id,id)};if(generation!==epoch.current || !connectedRef.current.includes(service.id) || serviceVersions.current.get(service.id)!==version)return;cancellationKeys.current.set(service.id+'/'+id,attempt);}
      const value = await api<S['AccessRequest']>(fetcher, '/api/services/' + encodeURIComponent(service.id) + '/requests/' + encodeURIComponent(id), cancel ? { method: 'DELETE', csrf: session!.csrf_token,key:attempt!.key,operation:attempt!.operation } : {});
      if (generation !== epoch.current || !connectedRef.current.includes(service.id) || serviceVersions.current.get(service.id) !== version) return;
      setRequests(items => ({ ...items, [service.id]: value }));

      setNotice('Agency request ' + value.state + '.');
    });
  }
  function respondInformation(service: S['Service'], request: S['AccessRequestV2']) {
    void run('request/' + service.id, async generation => {
      const version=serviceVersions.current.get(service.id);
      const result=await api<S['Launch']>(fetcher,'/api/v2/services/'+encodeURIComponent(service.id)+'/requests/'+encodeURIComponent(request.id)+'/information',{method:'POST',csrf:session!.csrf_token,body:{confirmed:true,expected_version:request.version}});
      if (generation !== epoch.current || !connectedRef.current.includes(service.id) || serviceVersions.current.get(service.id)!==version) return;
      window.location.assign(approvedInformationURL(result.url,window.location.origin));
    });
  }
  function confirmTransaction() {
    const chosen = confirmation!;
    setConfirmation(null);
    if (chosen.action === 'request_access') { submitRequest(chosen.service, true); return; }
    void run('launch/' + chosen.service.id, async generation => {
      const version = serviceVersions.current.get(chosen.service.id);
      try {
        const result = await api<S['Launch']>(fetcher, '/api/services/' + encodeURIComponent(chosen.service.id) + '/launch', { method: 'POST', csrf: session!.csrf_token, body: { confirmed: true, purpose: 'launch' } satisfies S['TransactionInput'] });
        if (generation !== epoch.current || !connectedRef.current.includes(chosen.service.id) || serviceVersions.current.get(chosen.service.id) !== version) return;
        window.location.assign(approvedLaunchURL(result.url, window.location.origin));
      } catch (cause) {
        if (generation !== epoch.current || serviceVersions.current.get(chosen.service.id) !== version) return;
        if(cause instanceof APIError && cause.verificationHandle)throw cause;
        const denied = cause instanceof APIError && cause.status === 403;
        setStatuses(items => items.map(item => item.service_id === chosen.service.id ? { ...item, effect: denied ? 'deny' : 'indeterminate', allowed_actions: [], reason_code: denied ? 'launch_not_authorized' : 'launch_outcome_unknown' } : item));
        throw cause;
      }
    });
  }
  function beginVerification() {
    void run('verification',async generation=>{
      try {
        const result=await api<S['Launch']>(fetcher,'/api/v2/verifications/'+encodeURIComponent(verification.handle!)+'/begin',{method:'POST',csrf:session!.csrf_token});
        if(generation!==epoch.current)return;
        const target=new URL(result.url,window.location.origin);
        if(target.origin!==window.location.origin || target.pathname!=='/verification/start' || !/^[A-Za-z0-9._~-]{32,128}$/.test(target.searchParams.get('handle')??''))throw new Error('Invalid verification destination');
        setVerification(value=>({...value,state:'started'}));window.location.assign(target.href);
      } catch(cause) {if(generation!==epoch.current)return; if(cause instanceof APIError && cause.status===403){setVerification(value=>({...value,state:'blocked'}));return;}setVerification(value=>({...value,state:'failed'}));throw cause;}
    });
  }
  function recoverVerification() {
    void run('verification',async generation=>{
      const value=await api<S['VerificationState']>(fetcher,'/api/v2/verifications/recover',{method:'POST',csrf:session!.csrf_token});
      if(generation!==epoch.current)return;
      setVerification(value);
      if(value.state!=='recovery_required'){await recoverSelections(generation);await refresh(generation);}
    });
  }
  function cancelVerification() {
    void run('verification',async generation=>{
      await api(fetcher,'/api/v2/verifications/cancel',{method:'POST',csrf:session!.csrf_token});
      if(generation===epoch.current)setVerification({state:'cancelled'});
    });
  }
  function consentDetails(service: S['Service']) {
    return <dl className="consent-details">
      <div><dt>Agency</dt><dd>{service.agency}</dd></div>
      <div><dt>Purpose</dt><dd>{service.purpose ?? service.description}</dd></div>
      <div><dt>What CAX receives</dt><dd>The current status, available actions, decision reason, and check time.</dd></div>
      <div><dt>When it ends</dt><dd>This session only. Permission ends at sign-out, after 15 minutes without checking or updating a service, or by the session deadline{session ? ' (' + formatTime(session.expires_at) + ')' : ''}.</dd></div>
      <div><dt>What stays with the agency</dt><dd>Agency-owned accounts and decisions. CAX keeps a temporary status summary.</dd></div>
    </dl>;
  }

  function serviceGroup(status: S['ServiceStatus']): Group {
    if (versionedRequests[status.service_id]?.state === 'information_required' || unknownRequests.includes(status.service_id)) {
      return 'attention';
    }
    return describeStatus(status).group;
  }

  function serviceCard(status: S['ServiceStatus']) {
    const service = catalog!.services.find(item => item.id === status.service_id);
    if (!service) return null;
    const summary = describeStatus(status);
    const request = requests[service.id];
    const versioned = versionedRequests[service.id];
    const requestID = versioned?.id ?? request?.id ?? status.request_ref;
    const transactionBusy = busy.includes('request/' + service.id) || busy.includes('launch/' + service.id);
    const fresh = Date.parse(status.valid_until) > Date.now();
    const needsRefresh = !fresh || status.state === 'unavailable' || status.effect === 'indeterminate';
    const canVerify = session?.verification_available && status.effect === 'assurance_required';
    const canLaunch = summary.group === 'ready' && status.allowed_actions.includes('launch');
    const pending = versioned ? ['pending', 'information_required'].includes(versioned.state) : request?.state === 'pending';
    const canRequest = fresh && status.allowed_actions.includes('request_access') && !pending && !unknownRequests.includes(service.id);
    const canCancel = pending || (!versioned && !request && status.state === 'pending' && requestID);
    const actions: { label: string; perform: () => void; disabled?: boolean }[] = [];
    if (versioned?.state === 'information_required') actions.push({
      label: 'Respond at ' + service.name,
      perform: () => respondInformation(service, versioned),
    });
    if (unknownRequests.includes(service.id)) actions.push({
      label: 'Retry same request for ' + service.name,
      perform: () => submitRequest(service),
    });
    if (needsRefresh) actions.push({
      label: 'Refresh all connected statuses',
      perform: () => {
        dashboardHeading.current?.focus();
        void run('refresh', refresh);
      },
      disabled: busy.includes('refresh'),
    });
    if (canVerify) actions.push({
      label: 'Review verification options for ' + service.name,
      perform: () => void run('request/' + service.id, async generation => {
        await api(fetcher, '/api/v2/services/' + encodeURIComponent(service.id) + '/verification', { method: 'POST', csrf: session!.csrf_token });
        if (generation === epoch.current) await refresh(generation);
      }),
    });
    if (canLaunch) actions.push({
      label: 'Open ' + service.name,
      perform: () => setConfirmation({ service, action: 'launch' }),
    });
    if (canRequest) actions.push({
      label: 'Request access to ' + service.name,
      perform: () => setConfirmation({ service, action: 'request_access' }),
    });
    if (requestID) actions.push({
      label: 'Check request for ' + service.name,
      perform: () => checkRequest(service, requestID),
    });

    return <article className="service-card" key={service.id} aria-label={service.name}>
      <p className="eyebrow">{service.agency} · Simulated service</p>
      <h3>{service.name}</h3>
      <p className={'badge ' + serviceGroup(status)}>{summary.label}</p>
      {request && !versioned && <p className="request-state">Request {request.state}</p>}
      {versioned && <p className="request-state">Request {versioned.state.replace('_', ' ')}</p>}
      {status.grant_deadline && <p>Agency access deadline: {formatTime(status.grant_deadline)}</p>}
      {status.grant_next_action && <p>{status.grant_next_action === 'wait_for_activation'
        ? 'Wait for activation.' : status.grant_next_action === 'request_access'
          ? 'A new approved request is required.' : 'Contact the agency about access changes.'}</p>}
      <div className="service-actions">
        {actions.map((action, index) => (
          <button key={action.label} type="button" className={index === 0 ? 'primary' : undefined}
            disabled={transactionBusy || action.disabled} onClick={action.perform}>{action.label}</button>
        ))}
        <a className={actions.length ? undefined : 'button primary'} href={service.support_url} rel="noreferrer">Agency support for {service.name}</a>
      </div>
      <p className="quiet">Last checked: {formatTime(status.checked_at)}</p>
      {request && <p className="quiet">Agency updated: {formatTime(request.updated_at)}</p>}
      <details>
        <summary>Why am I seeing this status?</summary>
        <p>You allowed a status check with {service.agency}. {explainStatus(status)}</p>
      </details>
      <div className="service-management">
        {canCancel && requestID && <button type="button" className="subtle" disabled={transactionBusy}
          onClick={() => checkRequest(service, requestID, true)}>
          {cancellationKeys.current.get(service.id + '/' + requestID)?.rejected
            ? 'Confirm cancellation of updated request' : 'Cancel request'} for {service.name}
        </button>}
        <button type="button" className="subtle" disabled={busy.includes('withdraw/' + service.id) || busy.includes('selection') || busy.includes('consent')}
          onClick={() => withdraw(service.id)}>Disconnect {service.name}</button>
      </div>
    </article>;
  }

  const visibleGroups = groups
    .filter(([group]) => filter === 'all' || filter === group)
    .map(([group, title]) => ({ group, title, services: statuses.filter(status => serviceGroup(status) === group) }))
    .filter(({ services }) => services.length > 0);
  const DashboardHeading = session ? 'h1' : 'h2';
  const dashboard = (
    <section id="my-services" className={session ? 'dashboard dashboard-signed-in' : 'dashboard'} aria-labelledby="my-heading">
      {session && <p className="demo-label">Sandbox demo</p>}
      <div className="section-heading dashboard-heading">
        <DashboardHeading id="my-heading" tabIndex={-1} ref={dashboardHeading}>My Services</DashboardHeading>
        {session && <div className="controls">
          <button type="button" onClick={() => setMasked(value => !value)}>{masked ? 'Show private details' : 'Hide private details'}</button>
          <button type="button" onClick={() => setList(value => !value)}>{list ? 'Card view' : 'List view'}</button>
          <button type="button" disabled={!connected.length || busy.includes('refresh')} onClick={() => void run('refresh', refresh)}>Refresh statuses</button>
        </div>}
      </div>
      {!session ? <p>Sign in, choose your services, and allow status checks to build your dashboard.</p> : <>
        <details className="session-details">
          <summary>Session and privacy details</summary>
          <p>Session ends by {formatTime(session.expires_at)} and after 15 minutes without checking or updating a service. Service choices stay only in this session.</p>
          <p>Disconnecting removes your CAX connection. Your agency account, grants, and requests stay with the agency.</p>
        </details>
        {error === refreshFailed && <div className="recovery-panel">
          <p role="alert">{error}</p>
          <button type="button" onClick={() => {
            dashboardHeading.current?.focus();
            void run('refresh', refresh);
          }}>Retry status refresh</button>
        </div>}
        {(verification.state === 'recovery_required' || verification.state === 'expired')
          ? <p>Private details are paused until verification recovery.</p>
          : !connected.length ? <div className="dashboard-empty">
            <p>No services connected. Explore below and choose what to check.</p>
            <a href="#explore">Explore demo services</a>
          </div> : masked ? <p>Private service details hidden. Show details when you are ready.</p> : <>
            <label className="filter">Filter services
              <select value={filter} onChange={event => setFilter(event.target.value)}>
                <option value="all">All connected services</option>
                {groups.map(([group, title]) => <option value={group} key={group}>{title}</option>)}
              </select>
            </label>
            {visibleGroups.length ? visibleGroups.map(({ group, title, services }) => (
              <section className="dashboard-group" key={group} aria-label={title}>
                <h2>{title}</h2>
                <div className={list ? 'service-list' : 'service-grid'}>{services.map(serviceCard)}</div>
              </section>
            )) : <p className="empty">{filter === 'all' ? 'Status is unavailable. Refresh statuses to try again.' : 'No services match this filter.'}</p>}
          </>}
      </>}
    </section>
  );

  return <>
    <a className="skip-link" href="#main">Skip to main content</a>
    <header className="site-header">
      <div className="header-inner">
        <a href="/" className="brand">
          <img className="brand-logo" src={caxLogo} alt="" width="760" height="400" />
          <span className="brand-name">Citizen Access Exchange{' '}<small>Service Connections</small></span>
        </a>
        <nav aria-label="Main">
          <a href="#explore">Explore services</a>
          <a href="#my-services">My Services</a>
        </nav>
        <div className="session-control">
          {checkingSession ? <p>Checking your session…</p> : logoutUnconfirmed
            ? <button className="primary" type="button" onClick={() => void signOut()} disabled={busy.includes('logout')}>{busy.includes('logout') ? 'Signing out…' : 'Retry sign-out'}</button>
            : session ? <button className="primary" type="button" onClick={() => void signOut()}>Sign out</button>
              : <a className="button primary" href="/auth/login" aria-describedby="sandbox-disclosure">{loginGov ? 'Sign in with Login.gov' : catalog ? 'Sign in with ' + providerLabel : 'Sign in'}</a>}
        </div>
      </div>
    </header>
    <main id="main">
      {!session && <section className="intro" aria-labelledby="intro-title">
        <p className="demo-label">Sandbox demo</p>
        <h1 id="intro-title">Explore services for your next step</h1>
        <p className="intro-lead">Find a demo service or start with a bundle. Sign in when you’re ready to check a service’s status.</p>
        <a className="button primary" href="#explore">Browse demo services</a>
        <p className="simulation" id="sandbox-disclosure">All agencies and their services are simulated. Sign-in does not establish eligibility or grant access.</p>
      </section>}
      {loginGov && loginArrival.recovery && <div className="recovery-panel">
        <p role="alert" tabIndex={-1} ref={loginRecovery}>{loginArrival.recovery}</p>
        <div className="controls">
          <a className="button primary" href="/auth/login">Try Login.gov sign-in again</a>
          <a href="https://www.login.gov/help/">Login.gov help</a>
        </div>
      </div>}
      <div className="announcements"><p role="status" aria-live="polite" aria-atomic="true">{notice}</p></div>
      {error === sessionEnded ? <div className="recovery-panel">
        <p role="alert" tabIndex={-1} ref={expiredSessionAlert}>{error}</p>
        <a className="button primary" href="/auth/login">Sign in again</a>
      </div> : error && error !== refreshFailed && <div className="recovery-panel"><p role="alert">{error}</p></div>}
      {session && <Verification value={verification} busy={busy.includes('verification')} onBegin={beginVerification} onRecover={recoverVerification} onCancel={cancelVerification} />}
      {session && dashboard}
      <section id="explore" aria-labelledby="explore-heading"><div className="section-heading"><div><p className="eyebrow">PUBLIC CATALOG</p><h2 id="explore-heading">Explore services</h2></div><span className="quiet">{catalog?.services.length ?? 0} demo services. No automatic connections.</span></div>
        {catalogError ? <div role="alert"><p>The public catalog is temporarily unavailable.</p><button type="button" onClick={() => void loadCatalog()}>Try catalog again</button></div> : !catalog ? <p>Loading public services…</p> : <>
          {!catalog.services.length && <p>No demo services are available right now.</p>}
          {catalog.bundles.length > 0 && <section className="discovery-group" aria-labelledby="bundles-heading">
            <h3 id="bundles-heading">Start with a bundle</h3>
            <div className="bundle-grid">
              {catalog.bundles.map(bundle => (
                <article key={bundle.id} className="bundle" aria-label={bundle.name}>
                  <h4>{bundle.name}</h4>
                  <p>{bundle.description}</p>
                  <details>
                    <summary>Why am I seeing this bundle?</summary>
                    <p>These are the same public recommendations for everyone. They are not based on your age, identity, browsing, or agency relationships. Choose a life-stage bundle to explore; no persona is inferred from your sign-in.</p>
                    <p>Bundle version: {bundle.version}</p>
                  </details>
                  {!masked && <>
                    <fieldset disabled={busy.includes('consent') || busy.includes('selection')}>
                      <legend>Edit your recommendations</legend>
                      <p>Selected: {(recommendations[bundle.id] ?? []).length} of {bundle.service_ids.length}</p>
                      {catalog.services.filter(service => bundle.service_ids.includes(service.id)).map(service => (
                        <div key={service.id}>
                          <label className="check">
                            <input type="checkbox" checked={(recommendations[bundle.id] ?? []).includes(service.id)}
                              onChange={() => setRecommendations(items => ({ ...items, [bundle.id]: toggle(items[bundle.id] ?? [], service.id) }))}
                              aria-label={'Recommend ' + service.name} />
                            {service.name} — {service.description}
                          </label>
                          <details className="bundle-permission">
                            <summary>Permission details for {service.name}</summary>
                            {consentDetails(service)}
                          </details>
                        </div>
                      ))}
                    </fieldset>
                    {!(recommendations[bundle.id] ?? []).length && <p>No recommendations selected. Choose at least one service to use this bundle.</p>}
                    <div className="controls">
                      <button type="button" disabled={!session || !(recommendations[bundle.id] ?? []).length || busy.includes('consent') || busy.includes('selection')}
                        onClick={() => applyBundle(bundle.id, recommendations[bundle.id] ?? [])}>Use selected recommendations</button>
                      {activeBundles[bundle.id] !== undefined && (
                        <button type="button" disabled={busy.includes('consent') || busy.includes('selection')}
                          onClick={() => applyBundle(bundle.id, [], true)}>Deactivate bundle</button>
                      )}
                      {activeBundles[bundle.id]?.some(id => selected.includes(id)) && (
                        <a href="#permission-review">Review status permission</a>
                      )}
                    </div>
                    {!session && <p className="quiet">Sign in to use this bundle.</p>}
                  </>}
                  <p className="quiet">Bundle selection does not grant access or authorize a status check. Applying edits withdraws any bundle connections you removed; replacements need separate consent.</p>
                </article>
              ))}
            </div>
          </section>}
          {catalog.services.length > 0 && <section className="discovery-group" aria-labelledby="individual-heading">
            <h3 id="individual-heading">Browse individual services</h3>
            <div className="service-grid">
              {catalog.services.map(service => (
                <article className="catalog-card" key={service.id} aria-label={service.name}>
                  <p className="eyebrow">{service.agency} · Simulated service</p>
                  <h4>{service.name}</h4>
                  <p>{service.description}</p>
                  <details>
                    <summary>Service details</summary>
                    <p>Service ID: {service.id}</p>
                    <p>Available actions: {service.allowed_actions.map(action => actionLabels[(action === 'status' ? 'view_status' : action) as keyof typeof actionLabels] ?? action).join(', ')}</p>
                  </details>
                  {loginGov && <LoginGovRequirements service={service} />}
                  <a href={service.support_url} rel="noreferrer">Support for {service.name}</a>
                  {!masked && <label className="check">
                    <input type="checkbox" checked={selected.includes(service.id) || connected.includes(service.id)}
                      disabled={checkingSession || connected.includes(service.id) || withdrawals.includes(service.id) || busy.includes('consent') || busy.includes('selection')}
                      onChange={() => selectManual(service.id)} aria-label={'Select ' + service.name} />
                    {connected.includes(service.id) ? 'Connected for this session' : selected.includes(service.id) ? 'Selected for review' : 'Select for review'}
                  </label>}
                  {!masked && selected.includes(service.id) && <a href="#permission-review">Review status permission</a>}
                </article>
              ))}
            </div>
          </section>}
          {!masked && <>
            {withdrawals.map(id => (
              <p className="withdrawal-recovery" key={id}>
                Disconnect has not been confirmed.{' '}
                <button type="button" disabled={busy.includes('withdraw/' + id)} onClick={() => withdraw(id)}>
                  Retry disconnect for {catalog.services.find(service => service.id === id)!.name}
                </button>
              </p>
            ))}
            <section className="consent" aria-labelledby="permission-review">
              <div className="section-heading">
                <h3 id="permission-review" tabIndex={-1}>Review status permission</h3>
                <p className="quiet">Selected count: {selected.length}</p>
              </div>
              {selected.length > 0 ? <>
                <p>You’re allowing CAX to check the status of the services below only for this signed-in session. To end a permission early, disconnect the service in My Services.</p>
                <div className="permission-items">
                  {catalog.services.filter(service => selected.includes(service.id)).map(service => (
                    <section key={service.id} aria-label={'Status permission for ' + service.name}>
                      <h4>{service.name}</h4>
                      {consentDetails(service)}
                    </section>
                  ))}
                </div>
                <p>Requesting access and opening a service each require a separate confirmation.</p>
              </> : <p>Choose an individual service or use a bundle to review its permission here.</p>}
              {session ? (
                <button className="primary" type="button" disabled={!selected.length || busy.includes('consent') || busy.includes('selection')} onClick={grant}>
                  {busy.includes('consent') ? 'Connecting…' : 'Allow selected status checks'}
                </button>
              ) : selected.length > 0 && <>
                <p>Sign in to give permission. Choose your services again after sign-in.</p>
                {!checkingSession && !logoutUnconfirmed && <a className="button primary" href="/auth/login">Sign in to review permission</a>}
              </>}
            </section>
          </>}
        </>}
      </section>
      {!session && dashboard}
    </main><footer>CAX sandbox demonstration · Agency decisions stay with each agency · No analytics or saved browser preferences</footer>
    {confirmation && <Confirmation service={confirmation.service.name} action={confirmation.action} onCancel={() => setConfirmation(null)} onConfirm={confirmTransaction} />}
  </>;
}
