// Succeeds when the network is set up and both servers answer.
import { access } from 'node:fs/promises'

await access('/tmp/ready')
for (const url of ['http://localhost:2582/_health', 'http://localhost:2583/xrpc/_health']) {
  const res = await fetch(url)
  if (!res.ok) throw new Error(`${url} answered ${res.status}`)
}
