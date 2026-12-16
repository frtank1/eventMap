-- +goose Up
-- Copied from 04_Backend/server/src/main/resources/db/migration/V18__map_reports.sql (Flyway V18).
-- «Неточность на карте» (18.11.2026): reports about addresses, buildings and entrances.
-- Sent without an account. The point and the shown address are public map data; the optional
-- contact is for the moderator only. No IP address or device identifier is stored.
CREATE TABLE map_reports (
    id VARCHAR(64) PRIMARY KEY,
    kind VARCHAR(24) NOT NULL CHECK (kind IN ('wrong_address', 'missing_building', 'demolished', 'new_building', 'wrong_entrance', 'other')),
    lat DOUBLE PRECISION NOT NULL,
    lng DOUBLE PRECISION NOT NULL,
    building_id VARCHAR(100),
    place_title VARCHAR(120) NOT NULL DEFAULT '',
    shown_address VARCHAR(202) NOT NULL DEFAULT '',
    comment VARCHAR(1000) NOT NULL DEFAULT '',
    contact VARCHAR(200),
    data_release VARCHAR(64) NOT NULL DEFAULT '',
    status VARCHAR(16) NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'fixed', 'rejected')),
    resolution VARCHAR(1000),
    resolved_at_ms BIGINT,
    created_at_ms BIGINT NOT NULL
);
CREATE INDEX map_reports_queue ON map_reports(status, created_at_ms);
