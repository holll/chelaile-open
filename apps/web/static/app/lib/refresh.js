import { useEffect, useState } from "preact/hooks";

export const refreshChoices = [
    { seconds: -1, label: "默认（15–20 秒）" },
    { seconds: 20, label: "每 20 秒" },
    { seconds: 30, label: "每 30 秒" },
    { seconds: 60, label: "每 60 秒" },
    { seconds: 0, label: "仅手动刷新" }
];

export function useRefresh({ preference, minimum = 15, enabled = true }) {
    const [tick, setTick] = useState(0);
    useEffect(() => {
        if (!enabled || preference === 0) return;
        const seconds = Math.max(minimum, preference);
        const timer = window.setInterval(() => {
            if (document.visibilityState === "visible") setTick((value) => value + 1);
        }, seconds * 1000);
        return () => window.clearInterval(timer);
    }, [preference, minimum, enabled]);
    return [tick, () => setTick((value) => value + 1)];
}
