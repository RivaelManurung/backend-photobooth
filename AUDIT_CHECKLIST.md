# Backend-Photobooth Production-Grade Audit Checklist

## Keamanan & Autentikasi (10 poin)
1. JWT access token expiry ≤15-30 menit?
2. JWT secret di environment variable?
3. Rate limiting di login/register?
4. Password hash bcrypt/argon2?
5. Middleware otorisasi konsisten?
6. Endpoint dev-only punya environment guard?
7. CORS whitelist origin?
8. SQL injection protection?
9. Mass assignment protection?
10. Secrets di .gitignore?

## Payment Integration (8 poin)
11. Idempotency key?
12. Reconciliation berkala?
13. Webhook signature verification?
14. DB transaction atomic?
15. Audit log payment?
16. GoPay sukses DB update gagal handling?
17. Webhook replay attack protection?
18. Timeout & retry policy?

## Secrets Management (3 poin)
19. Secrets di secret manager / env?
20. Proses rotasi secret jelas?
21. Password default diganti?

## Database & Integritas (7 poin)
22. Multi-step operasi pakai transaction?
23. Migration tool terstruktur?
24. Index di kolom sering di-query?
25. Connection pool dikonfigurasi?
26. Soft-delete konsisten?
27. Backup otomatis?
28. Skema ter-normalisasi?

## Error Handling & Resilience (6 poin)
29. Semua error ditangani eksplisit?
30. Circuit breaker/backoff retry?
31. Partial failure cleanup?
32. Graceful shutdown?
33. Validasi konsistensi?
34. Validasi parameter wajib?

## File Storage & Upload (6 poin)
35. Validasi tipe file?
36. Limit ukuran file?
37. Nama file random/UUID?
38. Bucket access policy private?
39. Cleanup orphan file?
40. Load image konsisten?

## API Design & Dokumentasi (4 poin)
41. Dokumentasi API (Swagger)?
42. Format error konsisten?
43. API versioning?
44. Pagination konsisten?

## Observability (5 poin)
45. Logging terstruktur (zap)?
46. Request ID/correlation ID?
47. Metrics (Prometheus)?
48. Alerting kondisi kritis?
49. Log tidak tampilkan data sensitif?

## Testing & QA (5 poin)
50. Unit test business logic?
51. Integration test?
52. Test skenario kegagalan?
53. Test coverage?
54. CI running go vet/test?

## Performance (4 poin)
55. Caching (Redis)?
56. Query N+1 dihindari?
57. Image processing async?
58. Load testing pernah dilakukan?

## Deployment & Infrastruktur (5 poin)
59. Env production/development terpisah?
60. Docker image multi-stage?
61. Health check cek dependencies?
62. Strategi rollback?
63. Resource limit set?

## WebSocket (3 poin)
64. Autentikasi WebSocket?
65. Limit koneksi per user?
66. Disconnect/reconnect handling?

## Kepatuhan & Privasi Data (2 poin)
67. Retention policy data pribadi?
68. Consent disclosure ke user?
