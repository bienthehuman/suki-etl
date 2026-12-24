const number = new Intl.NumberFormat('en-PH');
const time = new Intl.DateTimeFormat('en-PH', { timeZone: 'Asia/Manila', hour: 'numeric', minute: '2-digit' });
const dateTime = new Intl.DateTimeFormat('en-PH', {
    timeZone: 'Asia/Manila',
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
    second: '2-digit',
});

export const formatNumber = (value: number) => number.format(value);
export const formatTime = (value: string) => time.format(new Date(value));
export const formatDateTime = (value: string) => dateTime.format(new Date(value));

export function formatDelay(milliseconds: number) {
    if (milliseconds < 1000) {
        return 'Under 1 s';
    }
    const seconds = Math.round(milliseconds / 1000);
    if (seconds < 120) {
        return `${seconds} s`;
    }
    const minutes = Math.round(seconds / 60);

    return minutes < 120 ? `${formatNumber(minutes)} min` : `${formatNumber(Math.round(minutes / 60))} h`;
}
