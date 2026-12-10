// What each phone on this computer's USB has to save, for the card «Connessi ora».
// Kept here, not in the component: coming back to the overview shows the last
// comparison at once instead of asking the server again.
import { reactive } from "vue";
import { errorText, type Device } from "../api/client";
import type { Proposal } from "./phoneBackup";
import { compare, savedDestination, type Destination } from "./phoneBackupSession";
import { DEFAULT_PREFS } from "./phoneSections";
import { onIdentityChange } from "./session";
import type { UsbPhone } from "./usbPhones";

export interface ProposalState {
  key: string;
  loading: boolean;
  destination: Destination;
  proposal?: Proposal;
  error?: string;
}

/** By phone serial. */
export const proposals = reactive<Record<string, ProposalState>>({});
const seqs = new Map<string, number>();

onIdentityChange(() => {
  for (const k of Object.keys(proposals)) delete proposals[k];
});

/** Everything the comparison depends on: a change of any asks again. */
export function proposalKey(dev: Device, scanAt: number): string {
  const p = dev.backup_prefs ?? DEFAULT_PREFS;
  return [dev.id, dev.name, dev.last_backup_at ?? "", dev.plain_files, p.mode, p.photos, savedDestination(dev), scanAt].join("|");
}

/** Compares the phone's latest scan with where the device was backed up last. */
export async function refreshProposal(serial: string, dev: Device, phone: UsbPhone, force = false): Promise<void> {
  const scan = phone.scan;
  if (!scan) return;
  const key = proposalKey(dev, scan.at);
  if (!force && proposals[serial]?.key === key) return;
  const seq = (seqs.get(serial) ?? 0) + 1;
  seqs.set(serial, seq);
  const destination = savedDestination(dev);
  proposals[serial] = { key, loading: true, destination, proposal: proposals[serial]?.proposal };
  try {
    const p = await compare(dev, scan.entries, destination, dev.backup_prefs ?? DEFAULT_PREFS);
    if (seqs.get(serial) === seq) proposals[serial] = { key, loading: false, destination, proposal: p };
  } catch (e) {
    if (seqs.get(serial) === seq) proposals[serial] = { key, loading: false, destination, error: errorText(e) };
  }
}

/** Drops phones no longer connected. */
export function keepProposals(serials: Set<string>) {
  for (const s of Object.keys(proposals)) if (!serials.has(s)) delete proposals[s];
}
