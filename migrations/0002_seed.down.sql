-- OpsBay 0002_seed (down)
-- Removes the seeded default admin only. Any rows the Go server created
-- independently (different id) are left untouched.

BEGIN;

DELETE FROM users
WHERE id = 'u_1'
  AND username = 'admin'
  AND email = 'admin@opsbay.local';

COMMIT;
