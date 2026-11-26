// web/shared holds code both apps use. vitest only collects test files under
// its root, so the shared tests are pulled in here and run once, with admin's.
import "../../shared/qr.test";
