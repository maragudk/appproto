// Starts a local atproto network: an in-memory PLC and one PDS with Spaces.
// Nothing else runs: no AppView, relay, Postgres, or Redis.
import { writeFile } from 'node:fs/promises'
import { TestNetworkNoAppView } from '@atproto/dev-env'

const network = await TestNetworkNoAppView.create({
  plc: { port: 2582 },
  // With a hostname other than localhost, the PDS's own URL is https://<hostname>, without a port, in
  // DID documents and as the OAuth issuer. It still serves plain HTTP, so it needs a TLS proxy in front.
  pds: { port: 2583, hostname: 'pds.localhost' },
})

const shutdown = async () => {
  await network.close()
  process.exit(0)
}
process.once('SIGINT', shutdown)
process.once('SIGTERM', shutdown)

// The PDS answers requests slightly before the network is fully set up. This file says that it is.
await writeFile('/tmp/ready', '')
console.log(`ready: PLC ${network.plc.url}, PDS ${network.pds.ctx.cfg.service.publicUrl}`)
