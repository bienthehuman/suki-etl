import { Form, Head } from '@inertiajs/react';

const field =
    'mt-1 w-full rounded-md border border-axis bg-surface px-3 py-2 text-base outline-offset-2 focus-visible:outline-2 focus-visible:outline-accent';

export default function Login() {
    return (
        <main className="flex min-h-screen items-center justify-center bg-page p-6 text-ink">
            <Head title="Sign in" />
            <Form action="/login" method="post" resetOnError={['password']} className="w-full max-w-xs">
                {({ errors, processing }) => (
                    <div className="flex flex-col gap-4 text-sm">
                        <h1 className="text-xl font-semibold">Sign in to Agos</h1>
                        <label>
                            Email
                            <input
                                className={field}
                                type="email"
                                name="email"
                                autoComplete="username"
                                required
                                autoFocus
                            />
                        </label>
                        <label>
                            Password
                            <input
                                className={field}
                                type="password"
                                name="password"
                                autoComplete="current-password"
                                required
                            />
                        </label>
                        {(errors.email ?? errors.password) && (
                            <p role="alert" className="text-red-700 dark:text-red-400">
                                {errors.email ?? errors.password}
                            </p>
                        )}
                        <label className="flex items-center gap-2">
                            <input type="checkbox" name="remember" value="1" className="size-4" />
                            Keep me signed in
                        </label>
                        <button
                            disabled={processing}
                            className="rounded-md bg-[#2370cd] px-3 py-2.5 font-medium text-white outline-offset-2 hover:bg-[#1b64be] focus-visible:outline-2 focus-visible:outline-accent disabled:opacity-60"
                        >
                            {processing ? 'Signing in…' : 'Sign in'}
                        </button>
                    </div>
                )}
            </Form>
        </main>
    );
}
