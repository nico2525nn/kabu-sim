import {act,cleanup,fireEvent,render,screen,waitFor} from '@testing-library/react'
import {afterEach,it,expect,vi} from 'vitest'
import {AppProvider,useApp} from './state'
import * as api from './api'
afterEach(()=>{cleanup();vi.restoreAllMocks();localStorage.clear()})
it('old account refresh cannot cross logout and next login',async()=>{
 const a={id:'A',email:'a@test.invalid'},b={id:'B',email:'b@test.invalid'};
 vi.spyOn(api.auth,'me').mockResolvedValueOnce({user:a,settings:{}} as never).mockResolvedValue({user:b,settings:{}} as never)
 vi.spyOn(api.auth,'logout').mockResolvedValue(undefined)
 vi.spyOn(api.auth,'login').mockResolvedValue({user:b} as never)
 vi.spyOn(api.notifications,'list').mockResolvedValue({notifications:[]})
 vi.spyOn(api.system,'capabilities').mockResolvedValue({} as never)
 vi.spyOn(api,'connectEvents').mockImplementation(()=>()=>undefined)
 let old!:(x:any)=>void;
 vi.spyOn(api.accounts,'list').mockResolvedValueOnce({accounts:[{id:'A'}]} as never).mockImplementationOnce(()=>new Promise(r=>{old=r})).mockResolvedValue({accounts:[{id:'B'}]} as never)
 function Harness(){const app=useApp();return <><span data-testid='user'>{app.user?.email??'none'}</span><span data-testid='accounts'>{app.accounts.map(x=>x.id).join(',')}</span><button onClick={()=>void app.refreshAccounts()}>refresh</button><button onClick={()=>void app.logout()}>logout</button><button onClick={()=>void app.login('b@test.invalid','pw')}>login B</button></>}
 render(<AppProvider><Harness/></AppProvider>);
 await waitFor(()=>expect(screen.getByTestId('accounts')).toHaveTextContent('A'));
 fireEvent.click(screen.getByText('refresh'));await waitFor(()=>expect(api.accounts.list).toHaveBeenCalledTimes(2));
 fireEvent.click(screen.getByText('logout'));await waitFor(()=>expect(screen.getByTestId('user')).toHaveTextContent('none'));
 fireEvent.click(screen.getByText('login B'));await waitFor(()=>expect(screen.getByTestId('accounts')).toHaveTextContent('B'));
 await act(async()=>old({accounts:[{id:'A'}]}));
 expect(screen.getByTestId('user')).toHaveTextContent('b@test.invalid');expect(screen.getByTestId('accounts')).toHaveTextContent('B');
})
