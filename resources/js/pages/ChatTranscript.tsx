import { IntegrationID } from '../Destination';
import { Link } from '@inertiajs/react';
import Layout from '../Layout';
import type { ChatSession } from './ChatArchive';

type Message = {
    role: 'agent' | 'user'; speaker: string; principal: string; username: string; at: string; text: string;
    attachments: { name: string; kind: string }[];
};

export default function ChatTranscript({ transcript }: { transcript: {
    session: ChatSession; messages: Message[]; back_path: string; previous_path: string; next_path: string; older_path: string;
} }) {
    const { session, messages, back_path, previous_path, next_path, older_path } = transcript;
    return <Layout title="Session chat">
        <nav className="mb-3 form-actions mt-0" aria-label="Chat session navigation">
            <Link className="btn btn-outline-secondary" href={back_path}>Back to Chat sessions</Link>
            {previous_path && <Link className="btn btn-outline-secondary" href={previous_path}>Previous session</Link>}
            {next_path && <Link className="btn btn-outline-secondary" href={next_path}>Next session</Link>}
        </nav>
        <section className="card mb-4"><div className="card-body archive-metadata">
            <h2 className="h4">{session.label}</h2>
            <div className="action-row mb-3">
                <span className="badge text-bg-secondary">{session.channel}</span>
                <span className="badge text-bg-secondary">{session.audience}</span>
                <span className="badge text-bg-secondary">{session.subdivision}</span>
                <span className="badge text-bg-secondary">{session.status}</span>
            </div>
            <dl className="fact-list">
                <dt>Location</dt><dd>{session.title}{session.subdivision_label && ' · ' + session.subdivision_label}</dd>
                <dt>Locator</dt><dd>{session.locator}<IntegrationID id={session.integration_id} /></dd><dt>People</dt><dd>{session.person}</dd>
                <dt>Started</dt><dd>{session.started}</dd><dt>Latest activity</dt><dd>{session.activity}</dd>
                <dt>Messages</dt><dd>{session.message_count}</dd>
                {session.end_reason && <><dt>End reason</dt><dd>{session.end_reason} · {session.ended}</dd></>}
            </dl>
            {session.partial && <p className="alert alert-warning mt-3 mb-0">Partial coverage. Chat capture starts {session.coverage_start}.</p>}
            {session.status === 'Activation pending' && <p className="alert alert-warning mt-3 mb-0">Session activation is pending.</p>}
            {session.status === 'Status uncertain' && <p className="alert alert-warning mt-3 mb-0">The session’s current status is uncertain.</p>}
        </div></section>
        <section className="archive-transcript" aria-label="Session transcript">
            <h2 className="h4">Chat</h2>
            {older_path && <Link className="btn btn-outline-secondary mb-3" href={older_path}>Older messages</Link>}
            {messages.map((message, i) => <article className={'card archive-message archive-message-' + message.role + ' mb-3'} key={i}>
                <div className="card-body">
                    <div className="d-flex flex-wrap justify-content-between gap-2 mb-2">
                        <div><strong>{message.speaker}</strong> <span className="badge text-bg-secondary">{message.role}</span>
                            {message.principal && <div className="text-body-secondary small">{message.principal}{message.username && ' · @' + message.username}</div>}
                        </div>
                        <time className="small text-body-secondary">{message.at}</time>
                    </div>
                    <div className="archive-text">{message.text}</div>
                    {!!message.attachments.length && <ul className="list-unstyled mt-2 mb-0">
                        {message.attachments.map((item, index) => <li key={index} className="archive-attachment">
                            <i className="bi bi-paperclip" aria-hidden="true" /> {item.name}
                            {item.kind && <span className="text-body-secondary"> ({item.kind})</span>}
                        </li>)}
                    </ul>}
                </div>
            </article>)}
            {!messages.length && <section className="card"><div className="card-body">
                <h3 className="h5">No chat messages</h3><p className="mb-0 text-body-secondary">No user or agent chat has been captured for this session.</p>
            </div></section>}
        </section>
    </Layout>;
}
