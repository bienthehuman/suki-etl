import { Form, Head, router } from '@inertiajs/react';
import type { ReactNode } from 'react';
import { formatDateTime, formatDelay, formatNumber } from '../dashboard/format';
import { type Minute, MovementChart } from '../dashboard/MovementChart';
import { useIsStale, useReloadAfterReconnect } from '../dashboard/useFreshness';

interface Product {
    id: number;
    sku: string;
    name: string;
}

interface Props {
    user: string;
    warehouse: number;
    warehouses: { id: number; name: string }[];
    stock: {
        unitsIn: number;
        unitsOut: number;
        minutes: Minute[];
        lowStock: (Product & { onHand: number; reorderPoint: number })[];
        lowStockCount: number;
    };
    topProducts: (Product & { units: number })[];
    health: {
        rowsPerSecond: number | null;
        delayMs: number | null;
        openGaps: number;
        rejected: number;
        secondsSinceUpdate: number | null;
        lastMovementAt: string | null;
    };
}

export default function Dashboard({ user, warehouse, warehouses, stock, topProducts, health }: Props) {
    const stale = useIsStale(health);
    useReloadAfterReconnect();

    const chooseWarehouse = (id: string) =>
        router.get('/dashboard', id === '0' ? {} : { warehouse: id }, { preserveState: true, preserveScroll: true });

    return (
        <div className="min-h-screen bg-page text-ink">
            <Head title="Stock flow" />
            <div className="mx-auto flex max-w-6xl flex-col gap-4 p-4 sm:p-6">
                <header className="flex flex-wrap items-center justify-between gap-3">
                    <h1 className="text-xl font-semibold">Stock flow</h1>
                    <Form action="/logout" method="post" className="flex items-center gap-3 text-sm text-muted">
                        {user}
                        <button className="rounded-md border border-axis px-3 py-1.5 text-ink outline-offset-2 hover:bg-line focus-visible:outline-2 focus-visible:outline-accent">
                            Sign out
                        </button>
                    </Form>
                </header>

                <label className="flex items-center gap-2 text-sm">
                    Warehouse
                    <select
                        className="min-w-0 rounded-md border border-axis bg-surface px-2 py-1.5 outline-offset-2 focus-visible:outline-2 focus-visible:outline-accent"
                        value={warehouse}
                        onChange={(event) => chooseWarehouse(event.target.value)}
                    >
                        <option value={0}>All warehouses</option>
                        {warehouses.map(({ id, name }) => (
                            <option key={id} value={id}>
                                {name}
                            </option>
                        ))}
                    </select>
                </label>

                <div role="status">
                    {stale && (
                        <p className="rounded-md border border-[#fbb315] bg-[#fbb315]/15 px-4 py-3 text-sm">
                            <span aria-hidden="true">⚠ </span>
                            {health.secondsSinceUpdate === null
                                ? 'The pipeline hasn’t run yet, so there is no live data.'
                                : 'No update for over 10 seconds. This data may be out of date.'}
                        </p>
                    )}
                </div>

                <div className="grid gap-4 sm:grid-cols-2">
                    <Card title="Units in today">
                        <Figure>{formatNumber(stock.unitsIn)}</Figure>
                    </Card>
                    <Card title="Units out today">
                        <Figure>{formatNumber(stock.unitsOut)}</Figure>
                    </Card>
                </div>

                <Card title="Movements per minute, last 60 minutes">
                    <MovementChart minutes={stock.minutes} />
                </Card>

                <div className="grid items-start gap-4 lg:grid-cols-2">
                    <Card title="Top moving products, last hour">
                        <TopProducts products={topProducts} />
                    </Card>
                    <Card title="At or below reorder point">
                        <LowStock products={stock.lowStock} count={stock.lowStockCount} />
                    </Card>
                </div>

                <Card title="Pipeline health, all warehouses">
                    <dl className="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-5">
                        <Health label="Rows per second" value={health.rowsPerSecond} />
                        <Health label="Delay" value={health.delayMs === null ? null : formatDelay(health.delayMs)} />
                        <Health label="Open gaps" value={health.openGaps} />
                        <Health label="Rejected rows" value={health.rejected} />
                        <Health
                            label="Last movement"
                            value={health.lastMovementAt && formatDateTime(health.lastMovementAt)}
                        />
                    </dl>
                </Card>
                <p className="text-xs text-muted">Times are in Asia/Manila. Units include transfers.</p>
            </div>
        </div>
    );
}

function Card({ title, children }: { title: string; children: ReactNode }) {
    return (
        <section className="min-w-0 rounded-lg border border-line bg-surface p-4 sm:p-5">
            <h2 className="mb-3 text-sm text-muted">{title}</h2>
            {children}
        </section>
    );
}

function Figure({ children }: { children: ReactNode }) {
    return <p className="text-3xl font-semibold sm:text-4xl">{children}</p>;
}

function Health({ label, value }: { label: string; value: number | string | null }) {
    return (
        <div>
            <dt className="text-xs text-muted">{label}</dt>
            <dd className="mt-0.5 font-semibold">{typeof value === 'number' ? formatNumber(value) : (value ?? '–')}</dd>
        </div>
    );
}

function TopProducts({ products }: { products: Props['topProducts'] }) {
    if (products.length === 0) {
        return <p className="text-sm">Nothing has moved in the last hour.</p>;
    }

    return (
        <ol className="flex flex-col gap-2.5 text-sm">
            {products.map(({ id, sku, name, units }) => (
                <li key={id}>
                    <div className="flex justify-between gap-3">
                        <span className="truncate" title={sku}>
                            {name}
                        </span>
                        <span className="font-semibold tabular-nums">{formatNumber(units)} units</span>
                    </div>
                    <div
                        className="mt-1 h-1.5 rounded-r-full bg-(--type-1)"
                        style={{ width: `${(units / products[0].units) * 100}%` }}
                    />
                </li>
            ))}
        </ol>
    );
}

function LowStock({ products, count }: { products: Props['stock']['lowStock']; count: number }) {
    if (products.length === 0) {
        return <p className="text-sm">Every product is above its reorder point.</p>;
    }

    return (
        <>
            <table className="w-full table-fixed text-right text-sm tabular-nums">
                <thead className="text-xs text-muted">
                    <tr>
                        <th className="w-1/2 pb-1 text-left font-normal">Product</th>
                        <th className="pb-1 font-normal">On hand</th>
                        <th className="pb-1 font-normal">Reorder at</th>
                    </tr>
                </thead>
                <tbody>
                    {products.map(({ id, sku, name, onHand, reorderPoint }) => (
                        <tr key={id} className="border-t border-line">
                            <td className="truncate py-1.5 text-left" title={sku}>
                                {name}
                            </td>
                            <td className="py-1.5 font-semibold">{formatNumber(onHand)}</td>
                            <td className="py-1.5">{formatNumber(reorderPoint)}</td>
                        </tr>
                    ))}
                </tbody>
            </table>
            {count > products.length && (
                <p className="mt-2 text-xs text-muted">
                    Showing the {products.length} lowest of {formatNumber(count)}.
                </p>
            )}
        </>
    );
}
