import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/core/store.dart';

void main() {
  test('staff keep individual names independently of the business label', () {
    final store = AppStore.instance;
    final beforeMe = store.me;
    final beforeConfig = store.config;
    final beforePeople = store.people;
    final beforeAdmins = store.admins;
    addTearDown(() {
      store.me = beforeMe;
      store.config = beforeConfig;
      store.people = beforePeople;
      store.admins = beforeAdmins;
    });
    store.me = Me(id: 'u_owner', nick: 'Karan', isAdmin: true);
    store.config = const SiteConfig(adminName: 'NeighborDoor');
    store.admins = {'u_owner', 'u_support'};
    store.people = {
      'u_support': const Person(nick: 'Asha', area: '', upi: '', rep: {}),
    };
    expect(store.nameOf('u_owner'), 'Karan');
    expect(store.nameOf('u_support'), 'Asha');
  });
}
