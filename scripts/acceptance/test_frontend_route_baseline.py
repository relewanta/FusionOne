import unittest
import frontend_route_baseline as B
class FrontendRoutes(unittest.TestCase):
 def test_current_consumers(self):self.assertGreater(B.scan()['consumer_calls'],90)
 def test_removed_route_fails(self):
  with self.assertRaises(ValueError):B.inventory({'x.js':"import api from '../client.js'; api.post('/user/orders/quote', x)"},['GET /api/user/orders/quote'])
 def test_new_route_requires_baseline(self):
  with self.assertRaises(ValueError):B.inventory({'x.js':"import api from '../client.js'; api.get('/unknown')"},['GET /api/known'])
 def test_dynamic_method_closed(self):
  with self.assertRaises(ValueError):B.inventory({'x.js':"import api from '../client.js'; api.get('/known');api[method](path)"},['GET /api/known'])
 def test_unknown_dynamic_url_closed(self):
  with self.assertRaises(ValueError):B.inventory({'x.js':"import api from '../client.js'; api.get(path)"},['GET /api/known'])
 def test_new_raw_transport_closed(self):
  with self.assertRaises(ValueError):B.inventory({'x.js':"fetch('/api/known')"},['GET /api/known'])
 def test_template_and_slug_paths(self):
  r=B.inventory({'x.js':"import api from '../client.js'; api.get(`/user/orders/${encodeURIComponent(id)}`);api.get('/web/guides/' + encodeURIComponent(slug))"},['GET /api/user/orders/{id}','GET /api/web/guides/{slug}']);self.assertEqual(len(r),2)

 def test_transparent_barrel_alias_is_included(self):
  r=B.inventory({'x.vue':"import api from '@/api'; api.post('/admin/operations', x)"},['POST /api/admin/operations']);self.assertEqual(len(r),1)

 def test_direct_dead_url_fails(self):
  with self.assertRaises(ValueError):B.inventory({'x.vue':"const target='/api/missing?x='"},['GET /api/known'])
 def test_direct_known_url_is_included(self):
  r=B.inventory({'x.vue':"const target='/api/redirect?app='"},['GET /api/redirect']);self.assertEqual(r[0]['route'],'GET /api/redirect')
