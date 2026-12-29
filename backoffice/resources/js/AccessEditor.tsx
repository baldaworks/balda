import { Form, Link, usePage } from '@inertiajs/react';

export type AccessUser = {
    id: string;
    display_name: string;
    username: string;
    role: string;
    status: string;
    version: string;
    credential_version: string;
    credential_state: string;
    primary: boolean;
    bindings: {
        id: string; channel: string; integration_id?: string; principal: string; display_name: string;
        provider_username: string; provider_first_name: string;
    }[];
};

export default function AccessEditor({ user }: { user?: AccessUser }) {
    const error = usePage().props.errors.access;
    return (
        <Form action={user ? '/access/users/' + encodeURIComponent(user.id) : '/access/users'}
            method="post" resetOnError={['temporary_password']} resetOnSuccess={['temporary_password']}>
            {({ processing }) => <>
                <div className="card-body">
                    <div className="row g-3">
                        {!user && error && <div className="col-12"><p className="alert alert-danger mb-0" role="alert">{error}</p></div>}
                        {user && <input type="hidden" name="expected_version" value={user.version} />}
                        <div className="col-md-6">
                            <label className="form-label" htmlFor="access-display-name">Display name</label>
                            <input className="form-control" id="access-display-name" name="display_name" defaultValue={user?.display_name} maxLength={256} />
                        </div>
                        <div className="col-md-6">
                            <label className="form-label" htmlFor="access-username">Username</label>
                            <input className="form-control" id="access-username" name="username" defaultValue={user?.username} maxLength={256} required />
                        </div>
                        <div className="col-md-6">
                            <label className="form-label" htmlFor="access-role">Role</label>
                            <select className="form-select" id="access-role" name="role" defaultValue={user?.role ?? 'operator'}>
                                <option value="administrator">Administrator</option>
                                <option value="operator">Operator</option>
                            </select>
                        </div>
                        <div className="col-md-6">
                            <label className="form-label" htmlFor="access-status">Status</label>
                            <select className="form-select" id="access-status" name="status" defaultValue={user?.status ?? 'active'}>
                                <option value="active">Active</option>
                                <option value="disabled">Disabled</option>
                            </select>
                        </div>
                        {!user && <div className="col-12">
                            <label className="form-label" htmlFor="access-temp-password">Temporary password</label>
                            <input className="form-control" type="password" id="access-temp-password" name="temporary_password"
                                autoComplete="new-password" maxLength={1024} required />
                        </div>}
                        {user && user.bindings.length > 0 && <div className="col-12">
                            <div className="form-check">
                                <input className="form-check-input" id="access-impact" name="confirm_bot_impact" type="checkbox" value="true" />
                                <label className="form-check-label" htmlFor="access-impact">Acknowledge the effect on this user’s bot access.</label>
                            </div>
                        </div>}
                    </div>
                    <div className="form-actions">
                        <button className="btn btn-primary" type="submit" disabled={processing}>
                            {user ? 'Save user' : 'Create user'}
                        </button>
                        <Link href="/access" className="btn btn-outline-secondary">Cancel</Link>
                    </div>
                </div>
            </>}
        </Form>
    );
}
