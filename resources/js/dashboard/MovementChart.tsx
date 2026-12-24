import { type KeyboardEvent, useState } from 'react';
import { formatNumber, formatTime } from './format';

export interface Minute {
    at: string;
    movements: Partial<Record<string, number>>;
}

// Each type keeps its color whether or not the others are on screen.
const types = [
    { key: 'receipt', label: 'Receipts', color: 'var(--type-1)' },
    { key: 'shipment', label: 'Shipments', color: 'var(--type-2)' },
    { key: 'return', label: 'Returns', color: 'var(--type-3)' },
    { key: 'adjustment', label: 'Adjustments', color: 'var(--type-4)' },
    { key: 'count', label: 'Counts', color: 'var(--type-5)' },
    { key: 'transfer_out', label: 'Transfers out', color: 'var(--type-6)' },
    { key: 'transfer_in', label: 'Transfers in', color: 'var(--type-7)' },
];

const total = (minute: Minute) => types.reduce((sum, { key }) => sum + (minute.movements[key] ?? 0), 0);

/** Rounds up to 1, 2 or 5 times a power of ten, so the half-way tick is clean too. */
function axisTop(highest: number) {
    const power = 10 ** Math.floor(Math.log10(Math.max(highest, 1)));
    const top = [1, 2, 5, 10].map((step) => step * power).find((step) => step >= highest) ?? highest;

    return Math.max(top, 2);
}

export function MovementChart({ minutes }: { minutes: Minute[] }) {
    // Follow the minute, not its place, because the chart moves along each minute...
    const [selectedAt, setSelectedAt] = useState<string | null>(null);
    const selected = minutes.findIndex((minute) => minute.at === selectedAt);
    const top = axisTop(Math.max(...minutes.map(total)));

    const move = (event: KeyboardEvent) => {
        const step = { ArrowLeft: -1, ArrowRight: 1 }[event.key];
        if (step) {
            event.preventDefault();
            const from = selected < 0 ? minutes.length - 1 : selected + step;
            setSelectedAt(minutes[Math.min(Math.max(from, 0), minutes.length - 1)].at);
        } else if (event.key === 'Escape') {
            setSelectedAt(null);
        }
    };

    return (
        <div>
            <ul className="mb-4 flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted">
                {types.map(({ key, label, color }) => (
                    <li key={key} className="flex items-center gap-1.5">
                        <span className="size-2.5 rounded-xs" style={{ background: color }} />
                        {label}
                    </li>
                ))}
            </ul>

            <div className="flex gap-2">
                <div className="flex h-56 flex-col justify-between text-right text-xs leading-none text-muted tabular-nums">
                    <span>{formatNumber(top)}</span>
                    <span>{formatNumber(top / 2)}</span>
                    <span>0</span>
                </div>
                <div
                    className="relative h-56 min-w-0 flex-1 rounded-xs outline-offset-4 focus-visible:outline-2 focus-visible:outline-accent"
                    role="group"
                    aria-label="Movements per minute. Use the left and right arrow keys to read each minute."
                    tabIndex={0}
                    onKeyDown={move}
                    onBlur={() => setSelectedAt(null)}
                    onPointerLeave={() => setSelectedAt(null)}
                >
                    <div className="absolute inset-x-0 top-0 border-t border-line" />
                    <div className="absolute inset-x-0 top-1/2 border-t border-line" />
                    <div className="absolute inset-0 flex border-b border-axis">
                        {minutes.map((minute) => (
                            <div
                                key={minute.at}
                                className={`flex h-full flex-1 items-end justify-center px-px ${minute.at === selectedAt ? 'bg-line/60' : ''}`}
                                onPointerEnter={() => setSelectedAt(minute.at)}
                                onPointerDown={() => setSelectedAt(minute.at)}
                            >
                                <div
                                    className="flex w-full max-w-6 flex-col-reverse gap-px overflow-hidden rounded-t-xs sm:gap-0.5 sm:rounded-t"
                                    style={{ height: `${(total(minute) / top) * 100}%` }}
                                >
                                    {types.map(({ key, color }) => {
                                        const count = minute.movements[key];

                                        return count ? (
                                            <div key={key} style={{ background: color, flex: `${count} 1 0` }} />
                                        ) : null;
                                    })}
                                </div>
                            </div>
                        ))}
                    </div>
                    {selected >= 0 && <Readout minute={minutes[selected]} onLeft={selected >= minutes.length / 2} />}
                </div>
            </div>
            <div className="mt-1.5 flex justify-between pl-10 text-xs text-muted">
                <span>{formatTime(minutes[0].at)}</span>
                <span>{formatTime(minutes[Math.floor(minutes.length / 2)].at)}</span>
                <span>{formatTime(minutes[minutes.length - 1].at)}</span>
            </div>

            <details className="mt-4 text-sm">
                <summary className="cursor-pointer text-muted">Show as a table</summary>
                <div className="mt-2 max-h-72 overflow-auto">
                    <table className="w-full text-right tabular-nums">
                        <thead className="sticky top-0 bg-surface text-xs text-muted">
                            <tr>
                                <th className="py-1 pr-3 text-left font-normal">Minute</th>
                                {types.map(({ key, label }) => (
                                    <th key={key} className="px-2 py-1 font-normal">
                                        {label}
                                    </th>
                                ))}
                            </tr>
                        </thead>
                        <tbody>
                            {minutes.toReversed().map((minute) => (
                                <tr key={minute.at} className="border-t border-line">
                                    <td className="py-1 pr-3 text-left whitespace-nowrap">{formatTime(minute.at)}</td>
                                    {types.map(({ key }) => (
                                        <td key={key} className="px-2 py-1">
                                            {formatNumber(minute.movements[key] ?? 0)}
                                        </td>
                                    ))}
                                </tr>
                            ))}
                        </tbody>
                    </table>
                </div>
            </details>
        </div>
    );
}

function Readout({ minute, onLeft }: { minute: Minute; onLeft: boolean }) {
    return (
        <div
            role="status"
            className={`pointer-events-none absolute top-0 z-10 w-44 rounded-md border border-line bg-surface p-3 text-xs shadow-lg ${onLeft ? 'left-0' : 'right-0'}`}
        >
            <p className="mb-1.5 flex justify-between text-muted">
                {formatTime(minute.at)}
                <strong className="font-semibold text-ink">{formatNumber(total(minute))}</strong>
            </p>
            {types.map(({ key, label, color }) => (
                <p key={key} className="flex items-center gap-1.5 text-muted">
                    <span className="h-0.5 w-2.5" style={{ background: color }} />
                    {label}
                    <strong className="ml-auto font-semibold text-ink">
                        {formatNumber(minute.movements[key] ?? 0)}
                    </strong>
                </p>
            ))}
        </div>
    );
}
