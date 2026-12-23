import { router } from '@inertiajs/react';
import { useConnectionStatus } from '@laravel/echo-react';
import { useEffect, useRef, useState } from 'react';

const staleAfterSeconds = 10;

/** Reports whether the last update that reached this page is over 10 seconds old. */
export function useIsStale(health: { secondsSinceUpdate: number | null }) {
    const [staleHealth, setStaleHealth] = useState<object | null>(null);

    useEffect(() => {
        const remaining = Math.max(staleAfterSeconds - (health.secondsSinceUpdate ?? staleAfterSeconds), 0);
        const timer = setTimeout(() => setStaleHealth(health), remaining * 1000);

        return () => clearTimeout(timer);
    }, [health]);

    return staleHealth === health;
}

/** Reads everything from PostgreSQL again after the live connection was lost. */
export function useReloadAfterReconnect() {
    const status = useConnectionStatus();
    const wasConnected = useRef(false);
    const lostConnection = useRef(false);

    useEffect(() => {
        if (status !== 'connected') {
            lostConnection.current = wasConnected.current;

            return;
        }
        if (lostConnection.current) {
            router.reload();
        }
        wasConnected.current = true;
        lostConnection.current = false;
    }, [status]);
}
