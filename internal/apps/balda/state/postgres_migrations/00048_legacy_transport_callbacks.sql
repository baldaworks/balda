-- +goose Up
-- +goose StatementBegin
CREATE TABLE balda_confirmed_callbacks (
    integration_id TEXT NOT NULL REFERENCES balda_integration_origins (integration_id),
    endpoint TEXT NOT NULL CHECK (endpoint <> ''),
    PRIMARY KEY (integration_id, endpoint)
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE balda_confirmed_callbacks;
-- +goose StatementEnd
