import { useEffect, useRef } from 'react';
export default function Confirmation({ service, action, onCancel, onConfirm }: { service: string; action: 'request_access' | 'launch'; onCancel: () => void; onConfirm: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    const previous = document.activeElement as HTMLElement;
    const element = dialog.current!;
    if (typeof element.showModal === 'function') element.showModal();
    else element.setAttribute('open', '');
    cancel.current!.focus();
    return () => { if (typeof element.close === 'function' && element.open) element.close(); if (previous.isConnected) previous.focus(); };
  }, []);
  return <dialog ref={dialog} aria-labelledby="confirm-title" aria-describedby="confirm-description" onCancel={event => { event.preventDefault(); onCancel(); }}>
    <p className="eyebrow">SEPARATE TRANSACTION PERMISSION</p><h2 id="confirm-title">Confirm {action === 'launch' ? 'launch' : 'request access'}</h2>
    <p id="confirm-description">{action === 'launch' ? 'Open the protected simulated service' : 'Submit one simulated access request'} for <strong>{service}</strong>? The agency will check its current policy. Status permission alone does not authorize this action.</p>
    <div className="controls"><button type="button" ref={cancel} onClick={onCancel}>Go back</button><button className="primary" type="button" onClick={onConfirm}>Confirm {action === 'launch' ? 'launch' : 'request access'}</button></div>
  </dialog>;
}
