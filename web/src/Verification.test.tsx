import {cleanup,fireEvent,render,screen} from '@testing-library/react';
import {afterEach,expect,it,vi} from 'vitest';
import Verification from './Verification';
afterEach(cleanup);
it('requires deliberate begin/cancel and never submits the business operation',()=>{
 const onBegin=vi.fn(),onCancel=vi.fn();render(<Verification value={{state:'offered'}} busy={false} onBegin={onBegin} onCancel={onCancel} onRecover={vi.fn()}/>);
 expect(onBegin).not.toHaveBeenCalled();fireEvent.click(screen.getByText('Continue verification'));expect(onBegin).toHaveBeenCalledTimes(1);fireEvent.click(screen.getByText('Cancel verification'));expect(onCancel).toHaveBeenCalledTimes(1);
});
it('offers only explicit receipt recovery for an unknown return',()=>{
 const onRecover=vi.fn();render(<Verification value={{state:'recovery_required'}} busy={false} onBegin={vi.fn()} onCancel={vi.fn()} onRecover={onRecover}/>);
 expect(screen.queryByText('Continue verification')).toBeNull();fireEvent.click(screen.getByText('Recover verification return'));expect(onRecover).toHaveBeenCalledTimes(1);
});
it.each(['none','started','reconfirm','blocked','cancelled','failed','expired'] as const)('explains the %s outcome without automatic work',state=>{
 const callbacks={onBegin:vi.fn(),onCancel:vi.fn(),onRecover:vi.fn()};render(<Verification value={{state}} busy={false} {...callbacks}/>);
 expect(callbacks.onBegin).not.toHaveBeenCalled();expect(callbacks.onRecover).not.toHaveBeenCalled();
 if(state==='none')expect(screen.queryByRole('region')).toBeNull();else expect(screen.getByRole('region',{name:'Verification next step'})).toBeTruthy();
 if(state==='started'){fireEvent.click(screen.getByText('Cancel verification'));expect(callbacks.onCancel).toHaveBeenCalledTimes(1);}
});
