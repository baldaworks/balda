import { Link, usePage } from '@inertiajs/react';
import Layout from '../Layout';
export default function Error({ error }: { error: { status: number; message: string } }) {
    const { viewer } = usePage().props;
    return (
        <Layout title={'Error ' + error.status}>
            <div className="alert alert-danger" role="alert">
                {error.message}
            </div>
            <Link href={viewer ? '/' : '/login'} className="btn btn-primary">{viewer ? 'Overview' : 'Sign in'}</Link>
        </Layout>
    );
}
