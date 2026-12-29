-- Datenbank eines Auth-Service mit go-service-kit v0.15.1 (050 TC-005), einmal mit dessen Code erzeugt und mit pg_dump gesichert,
-- nie ändern: Admin Berta (Passwort berta-geheim-2026), carl gesperrt, dora mit Startpasswort; Bertas Sitzung offen, die
-- von carl beendet; zwei wartende Events (carl gesperrt, dora angelegt).
SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET transaction_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;
COMMENT ON SCHEMA public IS '';
SET default_tablespace = '';
SET default_table_access_method = heap;
CREATE TABLE public.event_outbox (
    "position" bigint NOT NULL,
    id uuid NOT NULL,
    name text NOT NULL,
    occurred_at timestamp with time zone NOT NULL,
    body jsonb NOT NULL,
    trace jsonb DEFAULT '{}'::jsonb NOT NULL
);
CREATE SEQUENCE public.event_outbox_position_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;
ALTER SEQUENCE public.event_outbox_position_seq OWNED BY public.event_outbox."position";
CREATE TABLE public.go_service_kit_migrations (
    version integer NOT NULL,
    applied_at timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE public.sessions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    ended_at timestamp with time zone
);
CREATE TABLE public.users (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name text NOT NULL,
    role text NOT NULL,
    active boolean DEFAULT true NOT NULL,
    password_hash text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    must_change_password boolean DEFAULT false NOT NULL,
    CONSTRAINT users_name_check CHECK ((name <> ''::text))
);
ALTER TABLE ONLY public.event_outbox ALTER COLUMN "position" SET DEFAULT nextval('public.event_outbox_position_seq'::regclass);
INSERT INTO public.event_outbox ("position", id, name, occurred_at, body, trace) VALUES (3, '8a76a911-596f-4caa-8927-7b7f336e8347', 'auth.user_changed.v1', '2026-12-29 03:33:11.788925+00', '{"role": "user", "status": "deactivated", "user_id": "9447cffc-c0d9-4cb9-bf1c-1e976c557d19", "changed_at": "2026-12-29T03:33:11.78889789Z", "occurred_at": "2026-12-29T03:33:11.78889789Z"}', '{"x-user-id": "ebb2d632-fc02-46ae-8f8e-394a9be1dfde", "traceparent": "00-78b01f083923c77a9fb7cdf2f604dd81-febaf5025a51aca9-01", "x-user-role": "admin"}');
INSERT INTO public.event_outbox ("position", id, name, occurred_at, body, trace) VALUES (4, 'a4842f1d-d365-43dc-bcd8-89fa4df15ed5', 'auth.user_changed.v1', '2026-12-29 03:33:11.811854+00', '{"role": "user", "status": "active", "user_id": "feb16756-e176-4e74-aa32-cbd52a921272", "changed_at": "2026-12-29T03:33:11.811830903Z", "occurred_at": "2026-12-29T03:33:11.811830903Z"}', '{"x-user-id": "ebb2d632-fc02-46ae-8f8e-394a9be1dfde", "traceparent": "00-9b7ae02df8670d0d45de26732080da5d-3cb57952fe956c88-01", "x-user-role": "admin"}');
INSERT INTO public.go_service_kit_migrations (version, applied_at) VALUES (1, '2026-12-29 03:33:11.515709+00');
INSERT INTO public.go_service_kit_migrations (version, applied_at) VALUES (2, '2026-12-29 03:33:11.519719+00');
INSERT INTO public.go_service_kit_migrations (version, applied_at) VALUES (3, '2026-12-29 03:33:11.520593+00');
INSERT INTO public.go_service_kit_migrations (version, applied_at) VALUES (4, '2026-12-29 03:33:11.522713+00');
INSERT INTO public.go_service_kit_migrations (version, applied_at) VALUES (5, '2026-12-29 03:33:11.523718+00');
INSERT INTO public.sessions (id, user_id, created_at, ended_at) VALUES ('e276a573-cb3a-4471-abbe-69e0097fb1ca', 'ebb2d632-fc02-46ae-8f8e-394a9be1dfde', '2026-12-29 03:33:11.668733+00', NULL);
INSERT INTO public.sessions (id, user_id, created_at, ended_at) VALUES ('a5d25230-df7d-4b4d-859f-29b9d9b42ccb', '9447cffc-c0d9-4cb9-bf1c-1e976c557d19', '2026-12-29 03:33:11.782869+00', '2026-12-29 03:33:11.78427+00');
INSERT INTO public.users (id, name, role, active, password_hash, created_at, updated_at, must_change_password) VALUES ('ebb2d632-fc02-46ae-8f8e-394a9be1dfde', 'Berta', 'admin', true, '$argon2id$v=19$m=19456,t=2,p=1$RQM+BeztwpfbZXhI8cR5Rg$3DF9pSjS0Xsv1VgNxMbtLMb/7HOJWdLHICssd2gRDgk', '2026-12-29 03:33:11.572283+00', '2026-12-29 03:33:11.73268+00', false);
INSERT INTO public.users (id, name, role, active, password_hash, created_at, updated_at, must_change_password) VALUES ('9447cffc-c0d9-4cb9-bf1c-1e976c557d19', 'carl', 'user', false, '$argon2id$v=19$m=19456,t=2,p=1$K3+x8ouq3NS8tLQwSfgeJw$3Q29dbk7h9ZDVrmWEz5UVlexVzxQ+FoMFpGJ5XdMH/g', '2026-12-29 03:33:11.759506+00', '2026-12-29 03:33:11.78427+00', true);
INSERT INTO public.users (id, name, role, active, password_hash, created_at, updated_at, must_change_password) VALUES ('feb16756-e176-4e74-aa32-cbd52a921272', 'dora', 'user', true, '$argon2id$v=19$m=19456,t=2,p=1$/XOBc9eWOCipPZnm0bdVzA$G/W/LndGj5yEF8wOz2WCLgfSixsio1HsGquGecS4R3o', '2026-12-29 03:33:11.811322+00', '2026-12-29 03:33:11.811322+00', true);
SELECT pg_catalog.setval('public.event_outbox_position_seq', 4, true);
ALTER TABLE ONLY public.event_outbox
    ADD CONSTRAINT event_outbox_id_key UNIQUE (id);
ALTER TABLE ONLY public.event_outbox
    ADD CONSTRAINT event_outbox_pkey PRIMARY KEY ("position");
ALTER TABLE ONLY public.go_service_kit_migrations
    ADD CONSTRAINT go_service_kit_migrations_pkey PRIMARY KEY (version);
ALTER TABLE ONLY public.sessions
    ADD CONSTRAINT sessions_pkey PRIMARY KEY (id);
ALTER TABLE ONLY public.users
    ADD CONSTRAINT users_pkey PRIMARY KEY (id);
CREATE INDEX sessions_open_by_user ON public.sessions USING btree (user_id) WHERE (ended_at IS NULL);
CREATE INDEX users_active_admins ON public.users USING btree (id) WHERE ((role = 'admin'::text) AND active);
CREATE UNIQUE INDEX users_name_key ON public.users USING btree (lower(name));
ALTER TABLE ONLY public.sessions
    ADD CONSTRAINT sessions_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id);
