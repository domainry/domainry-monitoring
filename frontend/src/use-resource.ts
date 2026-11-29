import { useCallback, useEffect, useRef, useState } from "react"

export type ResourceState<T> =
  | { kind: "loading"; value?: T }
  | { kind: "ready"; value: T }
  | { kind: "failed"; value?: T; error: Error }

export function useResource<T>(loader: (signal: AbortSignal) => Promise<T>, dependencies: readonly unknown[] = []) {
  const [revision, setRevision] = useState(0)
  const [state, setState] = useState<ResourceState<T>>({ kind: "loading" })
  const current = useRef<T | undefined>(undefined)

  useEffect(() => {
    const controller = new AbortController()
    setState({ kind: "loading", value: current.current })
    loader(controller.signal).then((value) => {
      current.current = value
      setState({ kind: "ready", value })
    }).catch((cause: unknown) => {
      if (controller.signal.aborted) return
      setState({ kind: "failed", value: current.current, error: cause instanceof Error ? cause : new Error("监控数据读取失败") })
    })
    return () => controller.abort()
    // The caller explicitly controls the request identity through dependencies.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [revision, ...dependencies])

  const reload = useCallback(() => setRevision((value) => value + 1), [])
  return { state, reload }
}
