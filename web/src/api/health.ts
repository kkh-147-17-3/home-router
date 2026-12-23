export type CheckState = 'ok' | 'failed' | 'pending' | 'unknown'
export type Severity = 'info' | 'warning' | 'critical'
export type HealthCheck = {
  key: string
  label: string
  status: CheckState
  severity: Severity
  detail: string
  at: number
  since: number
}
export type HealthIncident = {
  id: string
  key: string
  label: string
  severity: Severity
  status: 'open' | 'recovered' | 'interrupted' | 'event'
  start: number
  last: number
  durationMs: number
  count: number
  timeline: { at: number; state: string; detail: string }[]
  truncated?: boolean
  imported?: boolean
}
export type IncidentContext = {
  evidence: Pick<HealthCheck, 'key' | 'label' | 'at' | 'status'>[] | null
  wan?: { before: number; after: number }
}
export type InterfaceStats = {
  name: string
  link: CheckState
  speed: number
  duplex: string
  driver: string
  bus: string
  power: string
  changes: number
  rx: number
  tx: number
  counters: Record<string, number>
  delta: Record<string, number>
}
export type HostStats = {
  kernel: string
  uptime: number
  cores: number[] | null
  cpu: number
  softIRQ: number
  ioWait: number
  softDrops: number
  memory: number
  available: number
  swap: number
  swapFree: number
  disk: number
  diskFree: number
  temperature: number
  fd: number
  fdLimit: number
  ntp: CheckState
  goroutines: number
  heap: number
  sys: number
  gcs: number
  pause: number
  pci: { address: string; device: string; corrected: number; fatal: number; nonFatal: number }[]
}
export type Probe = {
  target: string
  method: string
  at: number
  rtt: number
  average: number
  maximum: number
  p95: number
  p99: number
  jitter: number
  loss: number
  samples: number
  timeouts: number
}
export type ServiceStats = {
  flows: { ip: string; count: number; rate: number }[] | null
  flowRate: number
  ctDrops: number
  earlyDrops: number
  insertFailed: number
  connections: number
  limit: number
  gateway: string
  wanIP: string
  poolFree: number
  poolSize: number
  leaseExpiry: number
  cacheSize: number
  cacheLimit: number
  evictions: number
  dnsRequests: number
  dnsFailed: number
  dnsStale: number
  dnsP95: number
  dnsP99: number
  dnsHits: number
  dnsOverlap: number
  dhcpReplies: number
  dhcpUnassigned: number
  dhcpMax: number
  traceOverruns: number
}
export type HealthData = {
  enabled: true
  at: number
  now: number
  started: number
  activeProbes: boolean
  primary: string
  checks: Record<string, HealthCheck>
  probes: Record<string, Probe>
  interfaces: Record<string, InterfaceStats>
  host: HostStats
  services: ServiceStats
  persistent: boolean
  dropped: number
  open: number
  revision: number
  days: number
}
export type HealthSummary = { enabled: false } | HealthData
export type Sample = {
  at: number
  rtt: number
  loss: number
  jitter: number
  dns: number
  rx: number
  tx: number
  drops: number
  missed: number
  flowRate: number
  cpu: number
  softIRQ: number
  memory: number
  ct: number
  internet: number
}
export type HealthSeries = {
  from: number
  to: number
  interval: number
  samples: Sample[]
  attempts: number
  successes: number
  measured: number
}
