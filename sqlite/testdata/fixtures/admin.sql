-- Insert an admin user
insert into users (id, name, active)
values ('u_f4958e9cd27a553b08092c790ea44fbb', 'Admin', 1);

-- Assign admin role to the user
insert into users_roles (user_id, role) values ('u_f4958e9cd27a553b08092c790ea44fbb', 'admin');
