export function privateNetworkEnvironmentChanged(draft, current) {
  return Boolean(draft.allow_private_networks) !== Boolean(current.allow_private_networks);
}
