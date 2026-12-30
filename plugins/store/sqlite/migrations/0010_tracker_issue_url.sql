-- Add issue_url column to tracker_links so write-back comments can target the real provider issue URL (K8).
ALTER TABLE tracker_links ADD COLUMN issue_url TEXT NOT NULL DEFAULT '';
