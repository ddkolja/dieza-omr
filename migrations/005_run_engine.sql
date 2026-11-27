-- Движок, выбранный пользователем перед распознаванием (go, seq, py-old, scanscore, musvit).
ALTER TABLE run ADD COLUMN engine text NOT NULL DEFAULT 'go';
