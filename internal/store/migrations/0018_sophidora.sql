-- S6: Links between incidents and Sophidora knowledge articles.
-- Articles live in Sophidora; Servidora stores only the link and cached
-- display metadata so links stay readable if Sophidora is offline.

CREATE TABLE incident_articles (
    id                    uuid PRIMARY KEY DEFAULT uuidv7(),
    incident_id           uuid NOT NULL REFERENCES records.incident ON DELETE CASCADE,
    page_id               varchar(120) NOT NULL DEFAULT '',
    title                 varchar(255) NOT NULL,
    url                   varchar(2000) NOT NULL,
    space_id              varchar(120) NOT NULL DEFAULT '',
    space_name            varchar(255) NOT NULL DEFAULT '',
    created_from_incident boolean NOT NULL DEFAULT false,
    linked_by             uuid REFERENCES users ON DELETE SET NULL,
    linked_at             timestamptz NOT NULL DEFAULT date_trunc('second', now())
);

CREATE INDEX incident_articles_incident_id ON incident_articles (incident_id, linked_at DESC, id DESC);
CREATE UNIQUE INDEX incident_articles_unique_page ON incident_articles (incident_id, page_id) WHERE page_id <> '';
CREATE UNIQUE INDEX incident_articles_unique_url ON incident_articles (incident_id, url) WHERE page_id = '';
