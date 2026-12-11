const renderHost = 'campusflow-afisha.onrender.com';
const clientIPHeader = 'X-CampusFlow-Client-IP';
const clientTimeHeader = 'X-CampusFlow-Client-Time';
const clientSignatureHeader = 'X-CampusFlow-Client-Signature';

export default {
  async fetch(request, env) {
    const upstream = new URL(request.url);
    upstream.protocol = 'https:';
    upstream.hostname = renderHost;
    upstream.port = '';

    const headers = new Headers(request.headers);
    headers.delete('host');
    headers.delete(clientIPHeader);
    headers.delete(clientTimeHeader);
    headers.delete(clientSignatureHeader);

    const clientIP = request.headers.get('CF-Connecting-IP');
    if (request.method === 'POST' && upstream.pathname.startsWith('/api/v1/auth/') && clientIP && env.AUTH_CLIENT_IP_PROXY_KEY) {
      const timestamp = Math.floor(Date.now() / 1000).toString();
      const encoder = new TextEncoder();
      const key = await crypto.subtle.importKey('raw', encoder.encode(env.AUTH_CLIENT_IP_PROXY_KEY),
        { name: 'HMAC', hash: 'SHA-256' }, false, ['sign']);
      const payload = encoder.encode([timestamp, clientIP, request.method, upstream.pathname].join('\n'));
      const signature = await crypto.subtle.sign('HMAC', key, payload);
      headers.set(clientIPHeader, clientIP);
      headers.set(clientTimeHeader, timestamp);
      headers.set(clientSignatureHeader, Array.from(new Uint8Array(signature), byte => byte.toString(16).padStart(2, '0')).join(''));
    }

    return fetch(new Request(upstream, request), { headers, redirect: 'manual' });
  },
};
