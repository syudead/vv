import { useCallback, useEffect, useState } from "react";

import { RequestFailed } from "../api/client";
import { errorText, type UiText } from "../i18n";

/** absent means an endpoint this build does not have returned 404. */
export type Load<T> =
  | { kind: "loading" }
  | { kind: "loaded"; value: T }
  | { kind: "absent" }
  | { kind: "failed"; reason: UiText };

const LOADING = { kind: "loading" } as const;

/** Loads once and on demand; change edits the loaded value and does nothing before it. */
export function useLoad<T>(
  get: (signal?: AbortSignal) => Promise<T>,
  absentOn404: boolean,
): [
  Load<T>,
  (signal?: AbortSignal) => Promise<void>,
  (change: (current: T) => T) => void,
] {
  const [state, setState] = useState<Load<T>>(LOADING);
  const load = useCallback(
    async (signal?: AbortSignal) => {
      setState(LOADING);
      try {
        const value = await get(signal);
        setState({ kind: "loaded", value });
      } catch (failure) {
        if (signal?.aborted) return;
        if (absentOn404 && failure instanceof RequestFailed && failure.status === 404) {
          setState({ kind: "absent" });
          return;
        }
        setState({ kind: "failed", reason: errorText(failure) });
      }
    },
    [get, absentOn404],
  );
  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);
  const change = useCallback(
    (edit: (current: T) => T) =>
      setState((state) =>
        state.kind === "loaded" ? { kind: "loaded", value: edit(state.value) } : state,
      ),
    [],
  );
  return [state, load, change];
}
