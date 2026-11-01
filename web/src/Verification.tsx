import type { components } from './api/generated';
type State=components['schemas']['VerificationState'];
export default function Verification({value,busy,onBegin,onRecover,onCancel}:{value:State;busy:boolean;onBegin:()=>void;onRecover:()=>void;onCancel:()=>void}) {
 if(value.state==='none')return null;
 return <section aria-label="Verification next step"><h3>Verification next step</h3>
 {value.state==='offered' && <><p>The agency requires additional verification for this operation. We will check whether your provider profile supports it before opening sign-in.</p><button type="button" disabled={busy} onClick={onBegin}>Continue verification</button><button type="button" disabled={busy} onClick={onCancel}>Cancel verification</button></>}
 {value.state==='started' && <><p>Verification is in progress. Returning or cancelling does not submit your operation.</p><button type="button" disabled={busy} onClick={onCancel}>Cancel verification</button></>}
 {value.state==='recovery_required' && <><p>The verification return could not be confirmed. Private actions are paused. Recover the return or sign out; your operation will not be replayed.</p><button type="button" disabled={busy} onClick={onRecover}>Recover verification return</button></>}
 {value.state==='expired' && <p>Verification expired or ended. Sign out, then sign in again to continue. Your transaction was not replayed.</p>}
 {value.state==='reconfirm' && <p>Verification returned and the agency checked the original action again. Review and confirm your transaction separately. No request or launch has been submitted.</p>}
 {value.state==='blocked' && <p>This provider profile cannot currently meet the agency requirement. No protected operation was performed. Use the agency support link.</p>}
 {(value.state==='cancelled'||value.state==='failed') && <p>Verification {value.state==='cancelled'?'was cancelled':'could not be completed'}. Your transaction was not replayed. You can retry the original operation while its permission remains valid.</p>}
 </section>;
}
