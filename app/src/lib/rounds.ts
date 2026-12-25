// A server test (ping or speed) as the Servers screen follows it: which
// servers are in the round and how far it got, per group and overall. Pure
// functions with no imports but types, so `pnpm test` (node --test) checks
// them as they are.

import type { Server, SpeedPhase, SpeedResult, SpeedRun } from './proto';

/**
 * A test round as the screen remembers it: the servers in it and when it
 * began. It outlives the daemon's State.test by a few seconds, so that the
 * outcome can be read before it fades.
 */
export interface Round {
  started: string;
  ids: Set<string>;
  own: boolean;
  /** When State.test went away (ms); null while the test runs. */
  ended: number | null;
}

/** How far a test got through some servers: a group, or all of them. */
export interface Progress {
  total: number;
  done: number;
  alive: number;
  running: number;
  /** waiting: none of them started; active; finished: all of them done. */
  phase: 'waiting' | 'active' | 'finished';
  /** The round is over and this is its outcome, about to fade. */
  ended: boolean;
}

/**
 * A speed test round as the Servers screen tracks it inline, both while it
 * runs and right after it ends so landed results and the summary stay visible.
 */
export interface SpeedRound {
  started: string;
  own: boolean;
  ids: string[];
  idSet: Set<string>;
  results: Map<string, SpeedResult>;
  current: string | null;
  phase: SpeedPhase | null;
  maxBytes: number;
  maxSeconds: number;
  /** When State.speed went away (ms); null while running. */
  ended: number | null;
  /** True when stopped manually before every server finished. */
  stopped: boolean;
  /** When a provider had more servers than SPEED_MAX, its original total. */
  cappedFrom: number | null;
}

export type SpeedCheck = 'queued' | 'running' | 'done';

/** How far a speed test got through a single group of servers. */
export interface SpeedGroupProgress {
  total: number;
  done: number;
  /** Highest measured Mbit/s within this group so far; null if none succeeded. */
  bestMbps: number | null;
  phase: 'waiting' | 'active' | 'finished';
  ended: boolean;
}

/** Builds or refreshes a SpeedRound snapshot from the daemon's live SpeedRun. */
export function syncSpeedRound(run: SpeedRun, prev: SpeedRound | null, cappedFrom: number | null = null): SpeedRound {
  const same = prev !== null && prev.started === run.started;
  return {
    started: run.started,
    own: run.own,
    ids: run.ids,
    idSet: same && prev.ids.length === run.ids.length ? prev.idSet : new Set(run.ids),
    results: new Map(run.results.map((r) => [r.id, r])),
    current: run.current,
    phase: run.phase,
    maxBytes: run.maxBytes,
    maxSeconds: run.maxSeconds,
    ended: null,
    stopped: false,
    cappedFrom: same ? prev.cappedFrom : cappedFrom,
  };
}

/** Where a server sits in the inline speed round. */
export function speedCheckOf(serverId: string, sr: SpeedRound | null): SpeedCheck | null {
  if (!sr || !sr.idSet.has(serverId)) return null;
  if (sr.ended === null && sr.current === serverId) return 'running';
  if (sr.results.has(serverId)) return 'done';
  if (sr.ended === null) return 'queued';
  return null;
}

/** Progress of an inline speed round across the servers of one group. */
export function speedProgressOf(servers: readonly Server[], sr: SpeedRound | null): SpeedGroupProgress | null {
  if (!sr) return null;
  let total = 0;
  let done = 0;
  let active = false;
  let bestMbps: number | null = null;
  for (const x of servers) {
    if (!sr.idSet.has(x.id)) continue;
    total++;
    const res = sr.results.get(x.id);
    if (res) {
      done++;
      if (res.mbps !== null && (bestMbps === null || res.mbps > bestMbps)) bestMbps = res.mbps;
    } else if (sr.ended === null && sr.current === x.id) {
      active = true;
    }
  }
  const ended = sr.ended !== null;
  if (total === 0 || (ended && done === 0)) return null;
  const phase = done === total || ended ? 'finished' : active || done > 0 ? 'active' : 'waiting';
  return { total, done, bestMbps, phase, ended };
}

/** The server got its result in this round. */
export function freshIn(server: Server, round: Round | null): boolean {
  return (
    round !== null &&
    round.ids.has(server.id) &&
    server.pingAt !== null &&
    Date.parse(server.pingAt) >= Date.parse(round.started)
  );
}

/**
 * Progress of a round over some servers. While the test runs each server
 * says where it is (check); once it is over, a result newer than the round's
 * start is what tells a tested server from one a stop left out.
 */
export function progressOf(servers: Server[], round: Round | null): Progress | null {
  if (!round) return null;
  let total = 0;
  let done = 0;
  let alive = 0;
  let running = 0;
  for (const x of servers) {
    if (!round.ids.has(x.id)) continue;
    total++;
    if (x.check === 'done' || (x.check === null && freshIn(x, round))) {
      done++;
      if (x.alive) alive++;
    } else if (x.check === 'running') {
      running++;
    }
  }
  const ended = round.ended !== null;
  // A stop left this group out altogether: there is nothing to say about it.
  if (total === 0 || (ended && done === 0)) return null;
  const phase = done === total || ended ? 'finished' : running > 0 || done > 0 ? 'active' : 'waiting';
  return { total, done, alive, running, phase, ended };
}
