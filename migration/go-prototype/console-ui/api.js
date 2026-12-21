export async function request(path, {method='GET', body, csrf, timeout=10000,signal}={}) {
  if (!path.startsWith('/api/') && !['/login','/logout'].includes(path)) throw Error('Invalid endpoint');
  const controller=new AbortController(), timer=setTimeout(()=>controller.abort(),timeout);
  const abort=()=>controller.abort();if(signal?.aborted)abort();else signal?.addEventListener('abort',abort,{once:true});
  try {
    const form=body instanceof FormData && path==='/api/console/profile' ? body : body ? new URLSearchParams(body) : undefined;
    if(form && csrf) form.set('csrf',csrf);
    const response=await fetch(path,{method,body:form,credentials:'same-origin',signal:controller.signal,redirect:'error'});
    if(!response.ok) throw Object.assign(Error('Request unavailable'),{status:response.status});
    if(response.status===204)return null;
    const text=await response.text();return text?JSON.parse(text):null;
  } finally {clearTimeout(timer);signal?.removeEventListener('abort',abort)}
}
