import type { Channel, Status } from './types'

let csrf=''
export class APIError extends Error {
  constructor(public status:number,public code:string,public upstream?:number,public options?:Channel[]){super(code)}
}
export async function api<T>(path:string,method='GET',body?:unknown,signal?:AbortSignal):Promise<T> {
  const headers:Record<string,string>={}
  if (body!==undefined) headers['Content-Type']='application/json'
  if (method!=='GET') headers['X-EchoCast-CSRF']=csrf
  const res=await fetch('/api/v1'+path,{method,headers,body:body===undefined?undefined:JSON.stringify(body),signal})
  if (!res.ok){
    const error=await res.json().catch(()=>({}))
    throw new APIError(res.status,error.error?.code||'operation_failed',error.error?.upstream_code,error.options)
  }
  return res.status===204||res.status===202&&res.headers.get('Content-Type')===null ? undefined as T : await res.json() as T
}
export async function status():Promise<Status> {
  const value=await api<Status>('/auth/status')
  csrf=value.csrf
  return value
}
export function query(params:Record<string,string|number|boolean>){return '?'+new URLSearchParams(Object.entries(params).map(([k,v])=>[k,String(v)]))}
